package engine

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	deltaVersion    = 1
	deltaMinChunk   = 16 << 10
	deltaMaxChunk   = 256 << 10
	deltaChunkMask  = 1<<16 - 1
	deltaMinFile    = 8 << 20
	maxDeltaChunks  = 1 << 18
	maxDeltaNameLen = 1 << 16
)

var deltaMagic = [8]byte{'L', 'P', 'S', 'D', 'E', 'L', 'T', '1'}

type deltaChunk struct {
	Length int    `json:"n"`
	Hash   string `json:"h"`
}

type deltaSignature struct {
	Version  int          `json:"v"`
	Size     int64        `json:"size"`
	MTime    int64        `json:"mtime"`
	Identity string       `json:"identity,omitempty"`
	Chunks   []deltaChunk `json:"chunks"`
}

var deltaGear = func() [256]uint64 {
	var table [256]uint64
	x := uint64(0x9e3779b97f4a7c15)
	for i := range table {
		x += 0x9e3779b97f4a7c15
		z := x
		z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
		z = (z ^ (z >> 27)) * 0x94d049bb133111eb
		table[i] = z ^ (z >> 31)
	}
	return table
}()

// deltaChunker splits a stream at content-defined boundaries. The gear hash and
// min/avg/max sizes follow the FastCDC idea: insertions only disturb the chunk
// around the edit instead of shifting every later fixed block.
type deltaChunker struct {
	r     io.Reader
	buf   []byte
	start int
	end   int
	eof   bool
}

func newDeltaChunker(r io.Reader) *deltaChunker {
	return &deltaChunker{r: r, buf: make([]byte, deltaMaxChunk)}
}

func (c *deltaChunker) next(ctx context.Context) ([]byte, error) {
	if err := ContextError(ctx); err != nil {
		return nil, err
	}
	if c.start > 0 {
		copy(c.buf, c.buf[c.start:c.end])
		c.end -= c.start
		c.start = 0
	}
	for c.end < len(c.buf) && !c.eof {
		n, err := c.r.Read(c.buf[c.end:])
		if n > 0 {
			c.end += n
		}
		if err == io.EOF {
			c.eof = true
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if c.end == 0 {
		return nil, io.EOF
	}
	limit := c.end
	var h uint64
	cut := limit
	for i, b := range c.buf[:limit] {
		h = h<<1 + deltaGear[b]
		n := i + 1
		if n >= deltaMinChunk && h&deltaChunkMask == 0 {
			cut = n
			break
		}
		if n >= deltaMaxChunk {
			cut = n
			break
		}
	}
	chunk := c.buf[:cut]
	c.start = cut
	return chunk, nil
}

func deltaDigest(chunk []byte) [32]byte {
	return sha256.Sum256(chunk)
}

func deltaIdentityHash(value string) ([32]byte, error) {
	raw, err := hex.DecodeString(value)
	if err != nil || len(raw) != 32 {
		return [32]byte{}, fmt.Errorf("增量块摘要无效")
	}
	var out [32]byte
	copy(out[:], raw)
	return out, nil
}

func computeDeltaSignature(ctx context.Context, f *os.File, size, mtime int64) (deltaSignature, error) {
	sig := deltaSignature{Version: deltaVersion, Size: size, MTime: mtime, Identity: identityFile(f)}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return sig, err
	}
	chunker := newDeltaChunker(f)
	for {
		chunk, err := chunker.next(ctx)
		if err == io.EOF {
			break
		}
		if err != nil {
			return sig, err
		}
		if len(sig.Chunks) >= maxDeltaChunks {
			return sig, fmt.Errorf("文件过大，无法建立增量签名")
		}
		digest := deltaDigest(chunk)
		sig.Chunks = append(sig.Chunks, deltaChunk{Length: len(chunk), Hash: hex.EncodeToString(digest[:])})
	}
	return sig, nil
}

func deltaOffsets(signature deltaSignature) ([]int64, error) {
	offsets := make([]int64, len(signature.Chunks))
	var offset int64
	for i, chunk := range signature.Chunks {
		if chunk.Length <= 0 || chunk.Length > deltaMaxChunk {
			return nil, fmt.Errorf("增量签名块大小无效")
		}
		offsets[i] = offset
		offset += int64(chunk.Length)
	}
	if offset != signature.Size {
		return nil, fmt.Errorf("增量签名大小不一致")
	}
	return offsets, nil
}

// writeDeltaPatch writes a self-contained recipe without ever buffering the
// source file. It returns the final source digest.
func writeDeltaPatch(ctx context.Context, source io.Reader, sourceSize int64, signature deltaSignature, w io.Writer) (string, error) {
	offsets, err := deltaOffsets(signature)
	if err != nil {
		return "", err
	}
	type target struct {
		offset int64
		length int
	}
	targets := make(map[[32]byte]target, len(signature.Chunks))
	for i, chunk := range signature.Chunks {
		digest, err := deltaIdentityHash(chunk.Hash)
		if err != nil {
			return "", err
		}
		if _, exists := targets[digest]; !exists {
			targets[digest] = target{offset: offsets[i], length: chunk.Length}
		}
	}
	if len(signature.Identity) > maxDeltaNameLen {
		return "", fmt.Errorf("增量基准标识过长")
	}
	if _, err := w.Write(deltaMagic[:]); err != nil {
		return "", err
	}
	if err := writeUint32(w, deltaVersion); err != nil {
		return "", err
	}
	if err := writeInt64(w, signature.Size); err != nil {
		return "", err
	}
	if err := writeInt64(w, signature.MTime); err != nil {
		return "", err
	}
	if err := writeUint16(w, uint16(len(signature.Identity))); err != nil {
		return "", err
	}
	if _, err := io.WriteString(w, signature.Identity); err != nil {
		return "", err
	}
	if err := writeInt64(w, sourceSize); err != nil {
		return "", err
	}
	full := sha256.New()
	chunker := newDeltaChunker(source)
	for {
		chunk, err := chunker.next(ctx)
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		full.Write(chunk)
		digest := deltaDigest(chunk)
		if match, ok := targets[digest]; ok && match.length == len(chunk) {
			if _, err := w.Write([]byte{1}); err != nil {
				return "", err
			}
			if err := writeInt64(w, match.offset); err != nil {
				return "", err
			}
			if err := writeUint32(w, uint32(len(chunk))); err != nil {
				return "", err
			}
			continue
		}
		if _, err := w.Write([]byte{2}); err != nil {
			return "", err
		}
		if err := writeUint32(w, uint32(len(chunk))); err != nil {
			return "", err
		}
		if _, err := w.Write(chunk); err != nil {
			return "", err
		}
	}
	if _, err := w.Write([]byte{0}); err != nil {
		return "", err
	}
	var sum [32]byte
	copy(sum[:], full.Sum(nil))
	if _, err := w.Write(sum[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum[:]), nil
}

// applyDeltaPatch rebuilds the source into out from the old base file. It
// verifies the patch's base identity/size and the final source digest.
func applyDeltaPatch(ctx context.Context, patch io.Reader, old *os.File, out io.Writer, baseSize int64, baseMTime int64, baseIdentity string, sourceSize int64) (string, error) {
	var magic [8]byte
	if _, err := io.ReadFull(patch, magic[:]); err != nil || magic != deltaMagic {
		return "", fmt.Errorf("增量补丁格式无效")
	}
	version, err := readUint32(patch)
	if err != nil || version != deltaVersion {
		return "", fmt.Errorf("增量补丁版本不支持")
	}
	gotBaseSize, err := readInt64(patch)
	if err != nil || gotBaseSize != baseSize {
		return "", fmt.Errorf("增量基准大小已变化")
	}
	gotBaseMTime, err := readInt64(patch)
	if err != nil || gotBaseMTime != baseMTime {
		return "", fmt.Errorf("增量基准时间已变化")
	}
	identityLen, err := readUint16(patch)
	if err != nil || int(identityLen) > maxDeltaNameLen {
		return "", fmt.Errorf("增量基准标识无效")
	}
	identity := make([]byte, identityLen)
	if _, err := io.ReadFull(patch, identity); err != nil || string(identity) != baseIdentity {
		return "", fmt.Errorf("增量基准已变化")
	}
	gotSourceSize, err := readInt64(patch)
	if err != nil || gotSourceSize != sourceSize || sourceSize < 0 {
		return "", fmt.Errorf("增量目标大小无效")
	}
	h := sha256.New()
	writer := io.MultiWriter(out, h)
	buffer := make([]byte, deltaMaxChunk)
	var total int64
	for {
		if err := ContextError(ctx); err != nil {
			return "", err
		}
		var op [1]byte
		if _, err := io.ReadFull(patch, op[:]); err != nil {
			return "", fmt.Errorf("增量补丁中断")
		}
		switch op[0] {
		case 0:
			var want [32]byte
			if _, err := io.ReadFull(patch, want[:]); err != nil || total != sourceSize {
				return "", fmt.Errorf("增量补丁长度不一致")
			}
			actual := hex.EncodeToString(h.Sum(nil))
			if actual != hex.EncodeToString(want[:]) {
				return "", fmt.Errorf("增量补丁校验失败")
			}
			return actual, nil
		case 1:
			offset, err := readInt64(patch)
			if err != nil {
				return "", err
			}
			length, err := readUint32(patch)
			if err != nil || length == 0 || int(length) > len(buffer) || offset < 0 || offset+int64(length) > baseSize {
				return "", fmt.Errorf("增量复制块无效")
			}
			if _, err := old.ReadAt(buffer[:length], offset); err != nil {
				return "", fmt.Errorf("读取增量基准失败：%w", err)
			}
			if _, err := writer.Write(buffer[:length]); err != nil {
				return "", err
			}
			total += int64(length)
		case 2:
			length, err := readUint32(patch)
			if err != nil || length == 0 || int(length) > len(buffer) {
				return "", fmt.Errorf("增量数据块无效")
			}
			if _, err := io.ReadFull(patch, buffer[:length]); err != nil {
				return "", fmt.Errorf("增量补丁中断")
			}
			if _, err := writer.Write(buffer[:length]); err != nil {
				return "", err
			}
			total += int64(length)
		default:
			return "", fmt.Errorf("增量补丁操作无效")
		}
		if total > sourceSize {
			return "", fmt.Errorf("增量输出超过目标大小")
		}
	}
}

func writeUint16(w io.Writer, v uint16) error {
	var b [2]byte
	binary.BigEndian.PutUint16(b[:], v)
	_, err := w.Write(b[:])
	return err
}

func writeUint32(w io.Writer, v uint32) error {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], v)
	_, err := w.Write(b[:])
	return err
}

func writeInt64(w io.Writer, v int64) error {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], uint64(v))
	_, err := w.Write(b[:])
	return err
}

func readUint16(r io.Reader) (uint16, error) {
	var b [2]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint16(b[:]), nil
}

func readUint32(r io.Reader) (uint32, error) {
	var b [4]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint32(b[:]), nil
}

func readInt64(r io.Reader) (int64, error) {
	var b [8]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return 0, err
	}
	return int64(binary.BigEndian.Uint64(b[:])), nil
}

func textLike(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".txt", ".log", ".md", ".json", ".csv", ".tsv", ".xml", ".yaml", ".yml", ".toml", ".ini", ".cfg", ".conf", ".sql", ".go", ".py", ".js", ".ts", ".jsx", ".tsx", ".vue", ".html", ".htm", ".css", ".scss", ".less", ".java", ".c", ".h", ".cc", ".cpp", ".hpp", ".rs", ".rb", ".php", ".sh", ".ps1", ".bat", ".cmd":
		return true
	default:
		return false
	}
}

var errDeltaFallback = errors.New("增量传输不可用")

// deltaEligible decides whether a push action can use the CDC patch. It is
// deliberately conservative: unsupported/short/unknown files use the existing
// whole-file or parallel-chunk path.
func deltaEligible(c *Client, action Action) bool {
	return c != nil && c.Info.Capabilities["delta_cdc"] &&
		action.Op == "copy" && action.Before != nil && action.After != nil &&
		action.Before.Kind == "file" && action.After.Kind == "file" &&
		action.Before.Size >= deltaMinFile && action.After.Size >= deltaMinFile &&
		action.After.Size > 0
}

// deltaPullEligible mirrors deltaEligible for the reverse direction. The
// receiver owns the old base file and uploads only its CDC signature.
func deltaPullEligible(c *Client, action Action) bool {
	return c != nil && c.Info.Capabilities["delta_pull"] &&
		action.Op == "copy" && action.Before != nil && action.After != nil &&
		action.Before.Kind == "file" && action.After.Kind == "file" &&
		action.Before.Size >= deltaMinFile && action.After.Size >= deltaMinFile &&
		action.After.Size > 0
}

func patchDigest(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", 0, err
	}
	h := sha256.New()
	if _, err := copyWithBuffer(h, f); err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), info.Size(), nil
}
