package engine

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
)

type countedReader struct {
	r    io.Reader
	ctx  context.Context
	hash io.Writer
	tick func(int64)
}

func (r *countedReader) Read(b []byte) (int, error) {
	if e := ContextError(r.ctx); e != nil {
		return 0, e
	}
	n, e := r.r.Read(b)
	if n > 0 {
		if r.hash != nil {
			r.hash.Write(b[:n])
		}
		if r.tick != nil {
			r.tick(int64(n))
		}
	}
	return n, e
}

func (c *Client) Upload(ctx context.Context, id, name, rootPath string, expected Entry, grant string, fast bool, tick func(int64), paths ...*TransferPaths) error {
	var pool *TransferPaths
	if len(paths) > 0 {
		pool = paths[0]
	}
	if pool != nil && expected.Size >= resumeLargeThreshold && c.Info.Capabilities["parallel_chunks"] {
		return c.uploadParallelChunks(ctx, pool, id, name, rootPath, expected, grant, fast, tick)
	}
	if pool != nil {
		client, release, err := pool.AcquireBytes(ctx, expected.Size)
		if err != nil {
			return err
		}
		err = client.upload(ctx, id, name, rootPath, expected, grant, fast, tick)
		release(err)
		return err
	}
	return c.upload(ctx, id, name, rootPath, expected, grant, fast, tick)
}

func (c *Client) upload(ctx context.Context, id, name, rootPath string, expected Entry, grant string, fast bool, tick func(int64)) error {
	if expected.Size >= resumeLargeThreshold && c.Info.Capabilities["resume_large"] {
		return c.uploadResumable(ctx, id, name, rootPath, expected, grant, fast, tick)
	}
	return c.uploadWhole(ctx, id, name, rootPath, expected, grant, fast, tick)
}

// Git and IDEs can briefly hold a file open for writing while a sync starts.
// Retry the source open instead of failing a complete project over a sharing
// violation; the file's size/mtime/hash are still verified before sending.
func openSourceRetry(ctx context.Context, root *os.Root, local string) (*os.File, error) {
	var file *os.File
	_, err := retryFileAction(ctx, newRetryBudget(), func() error {
		var openErr error
		file, openErr = root.Open(local)
		return openErr
	})
	if err != nil {
		return nil, err
	}
	return file, nil
}

func (c *Client) uploadWhole(ctx context.Context, id, name, rootPath string, expected Entry, grant string, fast bool, tick func(int64)) error {
	root, e := OpenSafeRoot(rootPath)
	if e != nil {
		return e
	}
	defer root.Close()
	local, e := RootSafe(root, name)
	if e != nil {
		return e
	}
	f, e := openSourceRetry(ctx, root, local)
	if e != nil {
		return e
	}
	defer f.Close()
	fi, e := f.Stat()
	if e != nil || !fi.Mode().IsRegular() || fi.Size() != expected.Size || fi.ModTime().UnixNano() != expected.MTime {
		return fmt.Errorf("文件已变化：%s", name)
	}
	if c.Info.Capabilities["text_gzip"] && textLike(name) && fi.Size() >= 1<<20 {
		handled, compressedErr := c.uploadCompressedText(ctx, id, name, f, fi, expected, grant, fast, tick)
		if compressedErr != nil {
			return compressedErr
		}
		if handled {
			return nil
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
	}
	sha := expected.Hash()
	if fast {
		sha = strings.Repeat("0", 64)
	}
	h := sha256.New()
	res, nonce, e := c.request(ctx, "PUT", "/jobs/"+id+"/file?path="+url.QueryEscape(name), &countedReader{f, ctx, h, tick}, fi.Size(), sha, grant, "")
	if e != nil {
		return e
	}
	var v struct {
		SHA string `json:"sha256"`
	}
	if e = c.response(res, nonce, &v); e != nil {
		return e
	}
	actual := hex.EncodeToString(h.Sum(nil))
	if fast && v.SHA != actual || !fast && actual != expected.Hash() {
		return fmt.Errorf("上传内容校验失败：%s", name)
	}
	after, e := f.Stat()
	if e != nil || after.Size() != fi.Size() || after.ModTime() != fi.ModTime() {
		return fmt.Errorf("发送期间文件发生变化：%s", name)
	}
	return nil
}

// uploadCompressedText streams a gzip copy to a temporary file, then sends it
// only if compression actually reduces the wire size. The receiver decompresses
// into the staging file and verifies the original SHA-256.
func (c *Client) uploadCompressedText(ctx context.Context, id, name string, source *os.File, info os.FileInfo, expected Entry, grant string, fast bool, tick func(int64)) (bool, error) {
	tmp, err := os.CreateTemp("", ".lps-upload-*")
	if err != nil {
		return false, err
	}
	path := tmp.Name()
	defer func() {
		tmp.Close()
		os.Remove(path)
	}()
	if _, err := source.Seek(0, io.SeekStart); err != nil {
		return false, err
	}
	gz, err := gzip.NewWriterLevel(tmp, gzip.BestSpeed)
	if err != nil {
		return false, err
	}
	h := sha256.New()
	_, err = copyWithBuffer(io.MultiWriter(gz, h), &contextReader{ctx: ctx, r: source})
	closeErr := gz.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil {
		err = tmp.Close()
	}
	if err != nil {
		return false, err
	}
	sourceSHA := hex.EncodeToString(h.Sum(nil))
	if expected.SHA != nil && sourceSHA != expected.Hash() {
		return false, fmt.Errorf("发送内容校验失败：%s", name)
	}
	compressedInfo, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	if compressedInfo.Size() >= expected.Size {
		return false, nil
	}
	after, err := source.Stat()
	if err != nil || after.Size() != info.Size() || after.ModTime() != info.ModTime() {
		return false, fmt.Errorf("发送期间文件发生变化：%s", name)
	}
	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer file.Close()
	var sent, reported int64
	reader := &countedReader{r: file, ctx: ctx, tick: func(n int64) {
		if tick == nil || compressedInfo.Size() <= 0 {
			return
		}
		sent += n
		want := sent * expected.Size / compressedInfo.Size()
		if want > expected.Size {
			want = expected.Size
		}
		if want > reported {
			tick(want - reported)
			reported = want
		}
	}}
	sha := expected.Hash()
	if fast {
		sha = strings.Repeat("0", 64)
	}
	res, nonce, err := c.request(ctx, "PUT", "/jobs/"+id+"/file?path="+url.QueryEscape(name), reader, compressedInfo.Size(), sha, grant, "gzip")
	if err != nil {
		return true, err
	}
	var v struct {
		SHA string `json:"sha256"`
	}
	if err = c.response(res, nonce, &v); err != nil {
		return true, err
	}
	if v.SHA != sourceSHA {
		return true, fmt.Errorf("上传内容校验失败：%s", name)
	}
	if tick != nil && reported < expected.Size {
		tick(expected.Size - reported)
	}
	after, err = source.Stat()
	if err != nil || after.Size() != info.Size() || after.ModTime() != info.ModTime() {
		return true, fmt.Errorf("发送期间文件发生变化：%s", name)
	}
	return true, nil
}

func (c *Client) uploadResumable(ctx context.Context, id, name, rootPath string, expected Entry, grant string, fast bool, tick func(int64)) error {
	root, err := OpenSafeRoot(rootPath)
	if err != nil {
		return err
	}
	defer root.Close()
	local, err := RootSafe(root, name)
	if err != nil {
		return err
	}
	f, err := openSourceRetry(ctx, root, local)
	if err != nil {
		return err
	}
	defer f.Close()
	initial, err := f.Stat()
	if err != nil || !initial.Mode().IsRegular() || initial.Size() != expected.Size || initial.ModTime().UnixNano() != expected.MTime {
		return fmt.Errorf("文件已变化：%s", name)
	}
	initialIdentity := identityFile(f)
	var state struct {
		Offset   int64  `json:"offset"`
		Complete bool   `json:"complete"`
		SHA      string `json:"sha256"`
	}
	route := "/jobs/" + id + "/offset?path=" + url.QueryEscape(name)
	if err = c.Call(ctx, http.MethodGet, route, nil, &state, grant); err != nil {
		return err
	}
	if state.Offset < 0 || state.Offset > expected.Size || state.Offset != expected.Size && state.Offset%resumeChunkBytes != 0 {
		return fmt.Errorf("对端续传位置无效")
	}
	if tick != nil && state.Offset > 0 {
		tick(state.Offset)
	}
	if state.Complete {
		if state.Offset != expected.Size || !fast && state.SHA != expected.Hash() {
			return fmt.Errorf("对端已完成文件校验不一致")
		}
	} else {
		for offset := state.Offset; offset < expected.Size; {
			if err := ContextError(ctx); err != nil {
				return err
			}
			length := min(int64(resumeChunkBytes), expected.Size-offset)
			chunk := make([]byte, int(length))
			read, readErr := f.ReadAt(chunk, offset)
			if readErr != nil && !(readErr == io.EOF && int64(read) == length) {
				return readErr
			}
			if int64(read) != length {
				return io.ErrUnexpectedEOF
			}
			chunkRoute := "/jobs/" + id + "/file?path=" + url.QueryEscape(name) + "&offset=" + strconv.FormatInt(offset, 10) + "&total=" + strconv.FormatInt(expected.Size, 10)
			res, nonce, requestErr := c.request(ctx, http.MethodPut, chunkRoute, bytes.NewReader(chunk), length, Digest(chunk), grant, "")
			if requestErr != nil {
				return requestErr
			}
			var ack struct {
				Offset   int64  `json:"offset"`
				Complete bool   `json:"complete"`
				SHA      string `json:"sha256"`
			}
			if err = c.response(res, nonce, &ack); err != nil {
				return err
			}
			next := offset + length
			if ack.Offset != next || ack.Complete != (next == expected.Size) || ack.Complete && !fast && ack.SHA != expected.Hash() {
				return fmt.Errorf("对端续传响应校验失败")
			}
			offset = ack.Offset
			if tick != nil {
				tick(length)
			}
			if ack.Complete {
				state = ack
			}
		}
	}
	after, err := f.Stat()
	currentPath, pathErr := root.Lstat(local)
	if err != nil || pathErr != nil || after.Size() != initial.Size() || after.ModTime() != initial.ModTime() || !os.SameFile(initial, currentPath) || initialIdentity != "" && identityFile(f) != initialIdentity {
		return fmt.Errorf("发送期间文件发生变化：%s", name)
	}
	return nil
}

func (c *Client) Batch(ctx context.Context, id, root string, actions []Action, grant string, fast bool, tick func(int64), paths ...*TransferPaths) error {
	if len(paths) > 0 && paths[0] != nil {
		var size int64
		for _, action := range actions {
			if action.After != nil {
				size += action.After.Size
			}
		}
		client, release, err := paths[0].AcquireBytes(ctx, size)
		if err != nil {
			return err
		}
		err = client.Batch(ctx, id, root, actions, grant, fast, tick)
		release(err)
		return err
	}
	return c.batch(ctx, id, root, actions, grant, fast, tick)
}

func (c *Client) batch(ctx context.Context, id, root string, actions []Action, grant string, fast bool, tick func(int64)) error {
	rootFS, e := OpenSafeRoot(root)
	if e != nil {
		return e
	}
	defer rootFS.Close()
	version := batchVersionFor(c.Info.Capabilities)
	profile := batchProfileFor(version)
	if len(actions) == 0 || len(actions) > profile.MaxFiles {
		return fmt.Errorf("批次文件数量无效")
	}
	names := make([]string, len(actions))
	size := int64(0)
	for i, action := range actions {
		if action.After == nil || action.After.Kind != "file" || action.After.Size < 0 || action.After.Size > profile.MaxFileBytes || action.After.Size > profile.PayloadBytes-size {
			return fmt.Errorf("批次文件大小无效")
		}
		names[i] = action.Path
		size += action.After.Size
	}
	header, e := json.Marshal(names)
	if e != nil {
		return e
	}
	if len(header) > profile.HeaderBytes {
		return fmt.Errorf("批次清单过大")
	}
	if int64(4+len(header))+size > profile.PacketBytes {
		return fmt.Errorf("批次总大小无效")
	}
	buffer, releaseBuffer, e := batchBufferPool(version).acquire(ctx)
	if e != nil {
		return e
	}
	defer releaseBuffer()
	body := (*buffer)[:4+len(header)+int(size)]
	binary.BigEndian.PutUint32(body[:4], uint32(len(header)))
	copy(body[4:], header)
	offset := 4 + len(header)
	for _, action := range actions {
		if err := ContextError(ctx); err != nil {
			return err
		}
		local, e := RootSafe(rootFS, action.Path)
		if e != nil {
			return e
		}
		file, e := openSourceRetry(ctx, rootFS, local)
		if e != nil {
			return e
		}
		initial, e := file.Stat()
		if e != nil || !initial.Mode().IsRegular() || initial.Size() != action.After.Size || initial.ModTime().UnixNano() != action.After.MTime {
			file.Close()
			return fmt.Errorf("文件已变化：%s", action.Path)
		}
		identity := identityFile(file)
		payload := body[offset : offset+int(action.After.Size)]
		_, e = io.ReadFull(file, payload)
		if e == nil {
			e = checkTransferSource(rootFS, file, local, initial, identity, action.Path)
		}
		closeErr := file.Close()
		if e != nil {
			return e
		}
		if closeErr != nil {
			return closeErr
		}
		if !fast && Digest(payload) != action.After.Hash() {
			return fmt.Errorf("内容已变化：%s", action.Path)
		}
		offset += len(payload)
	}
	if offset != len(body) {
		return fmt.Errorf("批次总大小无效")
	}
	wireBody := body
	encoding := ""
	if c.Info.Capabilities["batch_gzip"] && batchAllText(names) {
		if compressed := gzipBatch(body); compressed != nil {
			wireBody = compressed
			encoding = "gzip"
		}
	}
	wire := int64(0)
	counted := int64(0)
	reader := &countedReader{bytes.NewReader(wireBody), ctx, nil, func(n int64) {
		wire += n
		progress := size * wire / int64(len(wireBody))
		delta := progress - counted
		counted = progress
		if tick != nil {
			tick(delta)
		}
	}}
	route := "/jobs/" + id + "/batch" + batchRoute(version)
	res, nonce, e := c.request(ctx, "PUT", route, reader, int64(len(wireBody)), Digest(wireBody), grant, encoding)
	if e != nil {
		return e
	}
	return c.response(res, nonce, nil)
}
