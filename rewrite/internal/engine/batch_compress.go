package engine

import (
	"bytes"
	"compress/gzip"
)

// batchAllText is intentionally conservative: mixed text/binary trees keep the
// uncompressed path. A pure source/docs tree is where gzip reliably wins even
// with the two-sided CPU cost.
func batchAllText(names []string) bool {
	if len(names) == 0 {
		return false
	}
	for _, name := range names {
		if !textLike(name) {
			return false
		}
	}
	return true
}

// gzipBatch compresses an already-built packet. It returns nil when the
// compressed form is not sufficiently smaller, letting the caller keep the
// original bytes without a second copy.
func gzipBatch(body []byte) []byte {
	if len(body) < 256*1024 {
		return nil
	}
	var compressed bytes.Buffer
	compressed.Grow(len(body) / 2)
	writer, err := gzip.NewWriterLevel(&compressed, gzip.BestSpeed)
	if err != nil {
		return nil
	}
	if _, err = writer.Write(body); err != nil {
		_ = writer.Close()
		return nil
	}
	if err = writer.Close(); err != nil {
		return nil
	}
	if compressed.Len() >= len(body)*9/10 {
		return nil
	}
	return compressed.Bytes()
}
