package engine

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
)

func (c *Client) deltaSignature(ctx context.Context, id, name, grant string) (deltaSignature, error) {
	var signature deltaSignature
	route := "/jobs/" + id + "/delta-signature?path=" + url.QueryEscape(name)
	if err := c.Call(ctx, "GET", route, nil, &signature, grant); err != nil {
		return signature, err
	}
	if signature.Version != deltaVersion || signature.Size < 0 || len(signature.Chunks) == 0 {
		return signature, fmt.Errorf("%w: 对端未提供有效增量签名", errDeltaFallback)
	}
	return signature, nil
}

// uploadDelta builds a CDC patch and sends only it. It returns errDeltaFallback
// when the whole-file strategy should be used instead (no base, unsupported,
// or a patch larger than the source).
func (c *Client) uploadDelta(ctx context.Context, data, id, name, root string, expected, before Entry, signature deltaSignature, grant string, tick func(int64), paths ...*TransferPaths) error {
	if signature.Version != deltaVersion || signature.Size != before.Size || len(signature.Chunks) == 0 {
		return fmt.Errorf("%w: 增量签名与旧版本不匹配", errDeltaFallback)
	}
	rootFS, err := OpenSafeRoot(root)
	if err != nil {
		return err
	}
	defer rootFS.Close()
	local, err := RootSafe(rootFS, name)
	if err != nil {
		return err
	}
	source, err := rootFS.Open(local)
	if err != nil {
		return err
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != expected.Size || !matchesManifestMTime(info.ModTime(), expected.MTime) {
		return fmt.Errorf("文件已变化：%s", name)
	}
	if data == "" {
		data = os.TempDir()
	}
	if err := os.MkdirAll(data, 0700); err != nil {
		return err
	}
	patch, err := os.CreateTemp(data, ".lps-delta-*")
	if err != nil {
		return err
	}
	patchPath := patch.Name()
	defer func() {
		patch.Close()
		os.Remove(patchPath)
	}()
	encoding := ""
	writer := io.Writer(patch)
	var gz *gzip.Writer
	if textLike(name) {
		gz, err = gzip.NewWriterLevel(patch, gzip.BestSpeed)
		if err != nil {
			return err
		}
		writer = gz
		encoding = "gzip"
	}
	sourceSHA, err := writeDeltaPatch(ctx, source, expected.Size, signature, writer)
	if gz != nil {
		if closeErr := gz.Close(); err == nil {
			err = closeErr
		}
	}
	if err == nil {
		err = patch.Close()
	}
	if err != nil {
		return err
	}
	after, err := source.Stat()
	if err != nil || after.Size() != expected.Size || !matchesManifestMTime(after.ModTime(), expected.MTime) {
		return fmt.Errorf("发送期间文件发生变化：%s", name)
	}
	patchInfo, err := os.Stat(patchPath)
	if err != nil {
		return err
	}
	if patchInfo.Size() <= 0 || patchInfo.Size() >= expected.Size {
		return fmt.Errorf("%w: 增量补丁没有收益", errDeltaFallback)
	}
	digest, patchSize, err := patchDigest(patchPath)
	if err != nil {
		return err
	}
	if expected.SHA != nil && expected.Hash() != sourceSHA {
		return fmt.Errorf("发送内容校验失败：%s", name)
	}
	file, err := os.Open(patchPath)
	if err != nil {
		return err
	}
	defer file.Close()
	client := c
	release := func(error) {}
	if len(paths) > 0 && paths[0] != nil {
		chosen, done, err := paths[0].AcquireBytes(ctx, patchSize)
		if err != nil {
			return err
		}
		client, release = chosen, done
	}
	err = client.uploadDeltaStream(ctx, id, name, file, patchSize, digest, encoding, grant, sourceSHA, expected.Size, tick)
	release(err)
	return err
}

func (c *Client) uploadDeltaStream(ctx context.Context, id, name string, patch *os.File, patchSize int64, digest, encoding, grant, sourceSHA string, sourceSize int64, tick func(int64)) error {
	var sent, reported int64
	reader := &countedReader{r: patch, ctx: ctx, tick: func(n int64) {
		if tick == nil || patchSize <= 0 {
			return
		}
		sent += n
		want := sent * sourceSize / patchSize
		if want > sourceSize {
			want = sourceSize
		}
		if want > reported {
			tick(want - reported)
			reported = want
		}
	}}
	route := "/jobs/" + id + "/delta?path=" + url.QueryEscape(name)
	res, nonce, err := c.request(ctx, "PUT", route, reader, patchSize, digest, grant, encoding)
	if err != nil {
		return err
	}
	var response struct {
		SHA string `json:"sha256"`
	}
	if err = c.response(res, nonce, &response); err != nil {
		return err
	}
	if response.SHA != sourceSHA {
		return fmt.Errorf("增量上传校验失败：%s", name)
	}
	if tick != nil && reported < sourceSize {
		tick(sourceSize - reported)
	}
	return nil
}
