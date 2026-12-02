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
	"sync/atomic"
	"time"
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
	if e != nil || !fi.Mode().IsRegular() || fi.Size() != expected.Size || !matchesManifestMTime(fi.ModTime(), expected.MTime) {
		return fmt.Errorf("文件已变化：%s", name)
	}
	initialIdentity := identityFile(f)
	if c.Info.Capabilities["text_gzip"] && textLike(name) && fi.Size() >= 1<<20 {
		handled, compressedErr := c.uploadCompressedText(ctx, id, name, root, local, f, fi, initialIdentity, expected, grant, fast, tick)
		if compressedErr != nil {
			return compressedErr
		}
		if handled {
			return checkTransferSource(root, f, local, fi, initialIdentity, name)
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
	watchdog := newActivityWatchdog(ctx, 30*time.Second)
	defer watchdog.stop()
	var sent atomic.Int64
	var extended atomic.Bool
	reader := &countedReader{
		r:    f,
		ctx:  watchdog.ctx,
		hash: h,
		tick: func(n int64) {
			totalSent := sent.Add(n)
			if tick != nil {
				tick(n)
			}
			if totalSent >= fi.Size() {
				if extended.CompareAndSwap(false, true) {
					watchdog.extend(90 * time.Second)
				}
				return
			}
			watchdog.touch()
		},
	}
	res, nonce, e := c.request(watchdog.ctx, "PUT", "/jobs/"+id+"/file?path="+url.QueryEscape(name), reader, fi.Size(), sha, grant, "")
	if e != nil {
		return watchdog.err(e)
	}
	var v struct {
		SHA string `json:"sha256"`
	}
	if e = c.response(res, nonce, &v); e != nil {
		return watchdog.err(e)
	}
	watchdog.stop()
	actual := hex.EncodeToString(h.Sum(nil))
	if fast && v.SHA != actual || !fast && actual != expected.Hash() {
		return fmt.Errorf("上传内容校验失败：%s", name)
	}
	return checkTransferSource(root, f, local, fi, initialIdentity, name)
}

// uploadCompressedText streams a gzip copy to a temporary file, then sends it
// only if compression actually reduces the wire size. The receiver decompresses
// into the staging file and verifies the original SHA-256.
func (c *Client) uploadCompressedText(ctx context.Context, id, name string, root *os.Root, local string, source *os.File, info os.FileInfo, initialIdentity string, expected Entry, grant string, fast bool, tick func(int64)) (bool, error) {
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
	if err := checkTransferSource(root, source, local, info, initialIdentity, name); err != nil {
		return false, err
	}
	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer file.Close()
	watchdog := newActivityWatchdog(ctx, 30*time.Second)
	defer watchdog.stop()
	var sent, reported int64
	extended := false
	compressedSize := compressedInfo.Size()
	reader := &countedReader{r: file, ctx: watchdog.ctx, tick: func(n int64) {
		sent += n
		if sent >= compressedSize {
			if !extended {
				extended = true
				watchdog.extend(90 * time.Second)
			}
		} else {
			watchdog.touch()
		}
		if tick == nil || compressedSize <= 0 {
			return
		}
		want := sent * expected.Size / compressedSize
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
	res, nonce, err := c.request(watchdog.ctx, "PUT", "/jobs/"+id+"/file?path="+url.QueryEscape(name), reader, compressedSize, sha, grant, "gzip")
	if err != nil {
		return true, watchdog.err(err)
	}
	var v struct {
		SHA string `json:"sha256"`
	}
	if err = c.response(res, nonce, &v); err != nil {
		return true, watchdog.err(err)
	}
	watchdog.stop()
	if v.SHA != sourceSHA {
		return true, fmt.Errorf("上传内容校验失败：%s", name)
	}
	if tick != nil && reported < expected.Size {
		tick(expected.Size - reported)
	}
	if err := checkTransferSource(root, source, local, info, initialIdentity, name); err != nil {
		return true, err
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
	if err != nil || !initial.Mode().IsRegular() || initial.Size() != expected.Size || !matchesManifestMTime(initial.ModTime(), expected.MTime) {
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

// batchSourceFailures reports only the entries left out of an otherwise
// successful packet. The caller can commit the other files as usual.
type batchSourceFailures struct {
	files []ActionResult
}

func (e *batchSourceFailures) Error() string {
	return fmt.Sprintf("批次中 %d 个源文件无法读取", len(e.files))
}

func readBatchSource(ctx context.Context, folders *transferFolder, action Action, payload []byte, fast bool) error {
	folder, name, err := folders.file(action.Path, false)
	if err != nil {
		return err
	}
	if _, err = RootSafe(folder, name); err != nil {
		return err
	}
	file, err := openSourceRetry(ctx, folder, name)
	if err != nil {
		return err
	}
	defer file.Close()
	initial, err := file.Stat()
	if err != nil {
		return err
	}
	if !initial.Mode().IsRegular() || initial.Size() != action.After.Size || !matchesManifestMTime(initial.ModTime(), action.After.MTime) {
		return fmt.Errorf("文件已变化：%s", action.Path)
	}
	identity := identityFile(file)
	if _, err = io.ReadFull(file, payload); err != nil {
		return err
	}
	if err = checkTransferSource(folder, file, name, initial, identity, action.Path); err != nil {
		return err
	}
	if !fast && Digest(payload) != action.After.Hash() {
		return fmt.Errorf("内容已变化：%s", action.Path)
	}
	return nil
}

func batchFinalizeTimeout(fileCount int) time.Duration {
	const base = 90 * time.Second
	const maxTimeout = 5 * time.Minute
	scaled := time.Duration(fileCount) * 500 * time.Millisecond
	return min(maxTimeout, max(base, scaled))
}

func (c *Client) batch(ctx context.Context, id, root string, actions []Action, grant string, fast bool, tick func(int64)) error {
	rootFS, e := OpenSafeRoot(root)
	if e != nil {
		return e
	}
	defer rootFS.Close()
	folders := transferFolder{root: rootFS}
	defer folders.close()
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
	payloadStart := 4 + len(header)
	offset := payloadStart
	names = names[:0]
	sourceFailures := &batchSourceFailures{}
	for _, action := range actions {
		if err := ContextError(ctx); err != nil {
			return err
		}
		payload := body[offset : offset+int(action.After.Size)]
		if err := readBatchSource(ctx, &folders, action, payload, fast); err != nil {
			if ctx.Err() != nil {
				return ContextError(ctx)
			}
			sourceFailures.files = append(sourceFailures.files, ActionResult{Path: action.Path, Op: action.Op, State: ResultFailed, Message: err.Error()})
			continue
		}
		names = append(names, action.Path)
		offset += len(payload)
	}
	if len(names) == 0 {
		return sourceFailures
	}
	if len(sourceFailures.files) > 0 {
		header, e = json.Marshal(names)
		if e != nil {
			return e
		}
		size = int64(offset - payloadStart)
		copy(body[4+len(header):], body[payloadStart:offset])
		body = body[:4+len(header)+int(size)]
	}
	binary.BigEndian.PutUint32(body[:4], uint32(len(header)))
	copy(body[4:], header)
	wireBody := body
	encoding := ""
	if c.Info.Capabilities["batch_gzip"] && batchAllText(names) {
		if compressed := gzipBatch(body); compressed != nil {
			wireBody = compressed
			encoding = "gzip"
		}
	}
	watchdog := newActivityWatchdog(ctx, 30*time.Second)
	defer watchdog.stop()
	wire := int64(0)
	counted := int64(0)
	extended := false
	bodyLen := int64(len(wireBody))
	reader := &countedReader{bytes.NewReader(wireBody), watchdog.ctx, nil, func(n int64) {
		wire += n
		if wire >= bodyLen {
			if !extended {
				extended = true
				watchdog.extend(batchFinalizeTimeout(len(names)))
			}
		} else {
			watchdog.touch()
		}
		progress := size * wire / bodyLen
		delta := progress - counted
		counted = progress
		if tick != nil {
			tick(delta)
		}
	}}
	route := "/jobs/" + id + "/batch" + batchRoute(version)
	res, nonce, e := c.request(watchdog.ctx, "PUT", route, reader, bodyLen, Digest(wireBody), grant, encoding)
	if e != nil {
		return watchdog.err(e)
	}
	if err := watchdog.err(c.response(res, nonce, nil)); err != nil {
		return err
	}
	if len(sourceFailures.files) > 0 {
		return sourceFailures
	}
	return nil
}
