package engine

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
)

type cappedWriter struct {
	w   io.Writer
	n   int64
	max int64
}

func (w *cappedWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.max-w.n {
		return 0, fmt.Errorf("JSON 数据超过大小上限")
	}
	n, err := w.w.Write(p)
	w.n += int64(n)
	return n, err
}

type jsonValueEncoder struct {
	buf bytes.Buffer
	enc *json.Encoder
}

var jsonValueEncoders = sync.Pool{New: func() any { return &jsonValueEncoder{} }}

func writeJSONValue(w io.Writer, value any) error {
	encoder := jsonValueEncoders.Get().(*jsonValueEncoder)
	defer jsonValueEncoders.Put(encoder)
	encoder.buf.Reset()
	if encoder.enc == nil {
		encoder.enc = json.NewEncoder(&encoder.buf)
	}
	if err := encoder.enc.Encode(value); err != nil {
		return err
	}
	data := encoder.buf.Bytes()
	// Encoder.Encode terminates each value with a newline; this writer emits
	// compact JSON values separated by explicit commas.
	if n := len(data); n > 0 && data[n-1] == '\n' {
		data = data[:n-1]
	}
	_, err := w.Write(data)
	return err
}

func writeManifest(w io.Writer, manifest Manifest) error {
	if _, err := io.WriteString(w, "{"); err != nil {
		return err
	}
	first := true
	for name, entry := range manifest {
		if !first {
			if _, err := io.WriteString(w, ","); err != nil {
				return err
			}
		}
		first = false
		if err := writeJSONValue(w, name); err != nil {
			return err
		}
		if _, err := io.WriteString(w, ":"); err != nil {
			return err
		}
		if err := writeJSONValue(w, entry); err != nil {
			return err
		}
	}
	_, err := io.WriteString(w, "}")
	return err
}

func writeStringArray(w io.Writer, values []string) error {
	if _, err := io.WriteString(w, "["); err != nil {
		return err
	}
	for i, value := range values {
		if i > 0 {
			if _, err := io.WriteString(w, ","); err != nil {
				return err
			}
		}
		if err := writeJSONValue(w, value); err != nil {
			return err
		}
	}
	_, err := io.WriteString(w, "]")
	return err
}

func writePlanJSON(ctx context.Context, w io.Writer, plan Plan) error {
	bw := bufio.NewWriterSize(w, 64<<10)
	if err := writePlanJSONTo(ctx, bw, plan); err != nil {
		return err
	}
	return bw.Flush()
}

func writePlanJSONTo(ctx context.Context, w io.Writer, plan Plan) error {
	if _, err := io.WriteString(w, `{"source":`); err != nil {
		return err
	}
	if err := writeManifest(w, plan.Source); err != nil {
		return err
	}
	if _, err := io.WriteString(w, `,"target":`); err != nil {
		return err
	}
	if err := writeManifest(w, plan.Target); err != nil {
		return err
	}
	if _, err := io.WriteString(w, `,"selections":`); err != nil {
		return err
	}
	if err := writeJSONValue(w, plan.Selections); err != nil {
		return err
	}
	if len(plan.Exclusions) > 0 {
		if _, err := io.WriteString(w, `,"exclusions":`); err != nil {
			return err
		}
		if err := writeJSONValue(w, plan.Exclusions); err != nil {
			return err
		}
	}
	if _, err := io.WriteString(w, `,"quick":`); err != nil {
		return err
	}
	if err := writeJSONValue(w, plan.Quick); err != nil {
		return err
	}
	if _, err := io.WriteString(w, `,"mirror":`); err != nil {
		return err
	}
	if err := writeJSONValue(w, plan.Mirror); err != nil {
		return err
	}
	if _, err := io.WriteString(w, `,"skipped":`); err != nil {
		return err
	}
	if err := writeJSONValue(w, plan.Skipped); err != nil {
		return err
	}
	if _, err := io.WriteString(w, `,"no_bulk":`); err != nil {
		return err
	}
	if err := writeJSONValue(w, plan.NoBulk); err != nil {
		return err
	}
	if _, err := io.WriteString(w, `,"actions":[`); err != nil {
		return err
	}
	for i, action := range plan.Actions {
		if i&255 == 0 {
			if err := ContextError(ctx); err != nil {
				return err
			}
		}
		if i > 0 {
			if _, err := io.WriteString(w, ","); err != nil {
				return err
			}
		}
		if err := writeJSONValue(w, action); err != nil {
			return err
		}
	}
	_, err := io.WriteString(w, "]}")
	return err
}

func AtomicPlan(ctx context.Context, path string, plan Plan) (string, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".lps-plan-*")
	if err != nil {
		return "", err
	}
	tmp := file.Name()
	defer os.Remove(tmp)
	hash := sha256.New()
	limited := &cappedWriter{w: file, max: maxJSONBody}
	writer := &contextWriter{ctx: ctx, w: io.MultiWriter(limited, hash)}
	if err = writePlanJSON(ctx, writer, plan); err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return "", err
	}
	if closeErr != nil {
		return "", closeErr
	}
	if err = replaceFile(tmp, path); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func writeCompactJobRequest(w io.Writer, req Request) error {
	bw := bufio.NewWriterSize(w, 64<<10)
	if err := writeCompactJobRequestTo(bw, req); err != nil {
		return err
	}
	return bw.Flush()
}

func writeCompactJobRequestTo(w io.Writer, req Request) error {
	if _, err := io.WriteString(w, `{`); err != nil {
		return err
	}
	for i, field := range []struct {
		name  string
		value any
	}{
		{"direction", req.Direction},
		{"project", req.Project},
		{"kind", req.Kind},
		{"filename", req.Filename},
		{"directory_name", req.Directory},
		{"requester", req.Requester},
		{"requester_id", req.RequesterID},
		{"auto_approval_token", req.AutoToken},
		{"initiator", req.Initiator},
		{"request_id", req.RequestID},
		{"fast_send", req.Fast},
		{"resume", req.Resume},
		{"excludes", req.Excludes},
		{"plan_format", "compact-v1"},
	} {
		if i > 0 {
			if _, err := io.WriteString(w, ","); err != nil {
				return err
			}
		}
		if err := writeJSONValue(w, field.name); err != nil {
			return err
		}
		if _, err := io.WriteString(w, ":"); err != nil {
			return err
		}
		if err := writeJSONValue(w, field.value); err != nil {
			return err
		}
	}
	if _, err := io.WriteString(w, `,"plan":{"source":`); err != nil {
		return err
	}
	if err := writeManifest(w, req.Plan.Source); err != nil {
		return err
	}
	if _, err := io.WriteString(w, `,"target":`); err != nil {
		return err
	}
	if err := writeManifest(w, req.Plan.Target); err != nil {
		return err
	}
	if _, err := io.WriteString(w, `,"selections":`); err != nil {
		return err
	}
	if err := writeJSONValue(w, req.Plan.Selections); err != nil {
		return err
	}
	if len(req.Plan.Exclusions) > 0 {
		if _, err := io.WriteString(w, `,"exclusions":`); err != nil {
			return err
		}
		if err := writeJSONValue(w, req.Plan.Exclusions); err != nil {
			return err
		}
	}
	if _, err := io.WriteString(w, `,"quick":`); err != nil {
		return err
	}
	if err := writeJSONValue(w, req.Plan.Quick); err != nil {
		return err
	}
	if _, err := io.WriteString(w, `,"mirror":`); err != nil {
		return err
	}
	if err := writeJSONValue(w, req.Plan.Mirror); err != nil {
		return err
	}
	if _, err := io.WriteString(w, `,"skipped":`); err != nil {
		return err
	}
	if err := writeJSONValue(w, req.Plan.Skipped); err != nil {
		return err
	}
	_, err := io.WriteString(w, `}}`)
	return err
}

func writeManifestResponse(w io.Writer, manifest Manifest, skipped []string) error {
	if _, err := io.WriteString(w, `{"manifest":`); err != nil {
		return err
	}
	if err := writeManifest(w, manifest); err != nil {
		return err
	}
	if _, err := io.WriteString(w, `,"skipped_names":`); err != nil {
		return err
	}
	if err := writeStringArray(w, skipped); err != nil {
		return err
	}
	_, err := io.WriteString(w, `}`)
	return err
}

func tempFile(prefix string) (*os.File, error) {
	return os.CreateTemp("", "lps-"+prefix+"-*")
}

func hashTempFile(file *os.File) (string, error) {
	return hashTempFileContext(context.Background(), file)
}

func hashTempFileContext(ctx context.Context, file *os.File) (string, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	hash := sha256.New()
	if _, err := copyWithBuffer(hash, &contextReader{ctx: ctx, r: file}); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func prepareCompactJob(ctx context.Context, req Request) (path string, length int64, digest string, encoding string, cleanup func(), err error) {
	raw, err := tempFile("job-json")
	if err != nil {
		return "", 0, "", "", nil, err
	}
	paths := []string{raw.Name()}
	cleanup = func() {
		for _, name := range paths {
			_ = os.Remove(name)
		}
	}
	rawHash := sha256.New()
	rawSize := &countingWriter{w: io.MultiWriter(raw, rawHash)}
	limited := &cappedWriter{w: rawSize, max: maxJSONBody}
	if err = writeCompactJobRequest(&contextWriter{ctx: ctx, w: limited}, req); err != nil {
		raw.Close()
		cleanup()
		return "", 0, "", "", nil, err
	}
	if err = raw.Close(); err != nil {
		cleanup()
		return "", 0, "", "", nil, err
	}
	rawDigest := hex.EncodeToString(rawHash.Sum(nil))
	compressed, err := tempFile("job-gzip")
	if err != nil {
		cleanup()
		return "", 0, "", "", nil, err
	}
	paths = append(paths, compressed.Name())
	input, err := os.Open(raw.Name())
	if err != nil {
		compressed.Close()
		cleanup()
		return "", 0, "", "", nil, err
	}
	gzHash := sha256.New()
	compressedSize := &countingWriter{w: io.MultiWriter(compressed, gzHash)}
	gz, err := gzip.NewWriterLevel(compressedSize, gzip.BestSpeed)
	if err == nil {
		_, err = copyWithBuffer(gz, &contextReader{ctx: ctx, r: input})
	}
	if closeErr := input.Close(); err == nil {
		err = closeErr
	}
	if gz != nil {
		if closeErr := gz.Close(); err == nil {
			err = closeErr
		}
	}
	if closeErr := compressed.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		cleanup()
		return "", 0, "", "", nil, err
	}
	if compressedSize.n >= rawSize.n {
		_ = os.Remove(compressed.Name())
		paths = paths[:1]
		path, length, digest, encoding = raw.Name(), rawSize.n, rawDigest, ""
	} else {
		_ = os.Remove(raw.Name())
		paths = paths[1:]
		path, length, digest, encoding = compressed.Name(), compressedSize.n, hex.EncodeToString(gzHash.Sum(nil)), "gzip"
	}
	if length > maxJSONBody {
		cleanup()
		return "", 0, "", "", nil, fmt.Errorf("申请清单过大")
	}
	return path, length, digest, encoding, cleanup, nil
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (w *countingWriter) Write(p []byte) (int, error) {
	n, err := w.w.Write(p)
	w.n += int64(n)
	return n, err
}

type countingReader struct {
	r io.Reader
	n int64
}

func (r *countingReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	r.n += int64(n)
	return n, err
}

func decodeJSONReader(reader io.Reader, max int64, out any) error {
	counted := &countingReader{r: io.LimitReader(reader, max+1)}
	decoder := json.NewDecoder(counted)
	if out != nil {
		if err := decoder.Decode(out); err != nil {
			if counted.n > max {
				return fmt.Errorf("清单解压后过大")
			}
			return err
		}
	}
	if out != nil {
		if _, err := decoder.Token(); err != io.EOF {
			if counted.n > max {
				return fmt.Errorf("清单解压后过大")
			}
			return fmt.Errorf("JSON 数据含有多余内容")
		}
	} else if _, err := io.Copy(io.Discard, decoder.Buffered()); err != nil {
		return err
	}
	if _, err := io.Copy(io.Discard, counted); err != nil {
		return err
	}
	if counted.n > max {
		return fmt.Errorf("清单解压后过大")
	}
	return nil
}

func decodeJobRequest(ctx context.Context, body io.Reader, encoding, expectedDigest string) (Request, error) {
	var req Request
	wire, err := tempFile("job-wire")
	if err != nil {
		return req, err
	}
	defer os.Remove(wire.Name())
	defer wire.Close()
	hash := sha256.New()
	limited := io.LimitReader(body, maxJSONBody+1)
	n, err := copyWithBuffer(io.MultiWriter(wire, hash), &contextReader{ctx: ctx, r: limited})
	if err != nil {
		return req, err
	}
	if n > maxJSONBody {
		return req, fmt.Errorf("申请清单过大")
	}
	if hex.EncodeToString(hash.Sum(nil)) != expectedDigest {
		return req, fmt.Errorf("请求校验失败")
	}
	if _, err := wire.Seek(0, io.SeekStart); err != nil {
		return req, err
	}
	var reader io.Reader = wire
	var gz *gzip.Reader
	if encoding == "gzip" {
		gz, err = gzip.NewReader(wire)
		if err != nil {
			return req, err
		}
		defer gz.Close()
		reader = gz
	} else if encoding != "" {
		return req, fmt.Errorf("不支持的请求压缩格式")
	}
	if err := decodeJSONReader(&contextReader{ctx: ctx, r: reader}, maxJSONBody, &req); err != nil {
		return req, err
	}
	return req, nil
}

func writeManifestTemp(ctx context.Context, manifest Manifest, skipped []string) (*os.File, int64, error) {
	file, err := tempFile("manifest-json")
	if err != nil {
		return nil, 0, err
	}
	limited := &cappedWriter{w: file, max: maxJSONBody}
	w := &contextWriter{ctx: ctx, w: limited}
	bw := bufio.NewWriterSize(w, 64<<10)
	if err = writeManifestResponse(bw, manifest, skipped); err != nil {
		file.Close()
		os.Remove(file.Name())
		return nil, 0, err
	}
	if err = bw.Flush(); err != nil {
		file.Close()
		os.Remove(file.Name())
		return nil, 0, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		os.Remove(file.Name())
		return nil, 0, err
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		file.Close()
		os.Remove(file.Name())
		return nil, 0, err
	}
	return file, info.Size(), nil
}

type contextWriter struct {
	ctx context.Context
	w   io.Writer
}

func (w *contextWriter) Write(p []byte) (int, error) {
	if err := ContextError(w.ctx); err != nil {
		return 0, err
	}
	return w.w.Write(p)
}

func gzipTemp(ctx context.Context, source *os.File) (*os.File, int64, error) {
	if _, err := source.Seek(0, io.SeekStart); err != nil {
		return nil, 0, err
	}
	out, err := tempFile("manifest-gzip")
	if err != nil {
		return nil, 0, err
	}
	gz, err := gzip.NewWriterLevel(out, gzip.BestSpeed)
	if err != nil {
		out.Close()
		os.Remove(out.Name())
		return nil, 0, err
	}
	_, copyErr := copyWithBuffer(gz, &contextReader{ctx: ctx, r: source})
	closeErr := gz.Close()
	if copyErr != nil || closeErr != nil {
		out.Close()
		os.Remove(out.Name())
		if copyErr != nil {
			return nil, 0, copyErr
		}
		return nil, 0, closeErr
	}
	info, err := out.Stat()
	if err != nil {
		out.Close()
		os.Remove(out.Name())
		return nil, 0, err
	}
	if _, err = out.Seek(0, io.SeekStart); err != nil {
		out.Close()
		os.Remove(out.Name())
		return nil, 0, err
	}
	return out, info.Size(), nil
}
