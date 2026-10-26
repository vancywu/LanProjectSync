package engine

import (
	"net/http"
	"strconv"
)

// Batch protocol versions. v1 is the original 256-file limit, v2 raised the
// file count to 1024, and v3 raises both the packet and the per-file limits.
const (
	batchVersionLegacy = 1
	batchVersionV2     = 2
	batchVersionV3     = 3
)

// maxBatchHeaderBytes bounds the JSON name/manifest table inside one packet.
// v3 reserves 1 MiB for names and 3 MiB for file bytes, so a full 4 MiB packet
// buffer is enough for both.
const maxBatchHeaderBytes = Chunk - 4096

// maxConcurrentBatchPacks is the v2/v3 packet budget. Their buffer pools have
// the same number of slots, so this is the real packet concurrency rather than
// a number that only applies before memory backpressure. v1 keeps its original
// 16-slot pool for old peers.
const maxConcurrentBatchPacks = 32

// maxBufferedBatchResponses bounds the v3 pull responses that are built in
// memory to provide an exact Content-Length and X-Proof header. Additional
// length-capable requests fall back to the legacy streaming/trailer response,
// which keeps the worst-case response buffer count independent of BatchSlots.
const maxBufferedBatchResponses = 8

type batchProfile struct {
	Version      int
	MaxFiles     int
	MaxFileBytes int64
	PayloadBytes int64
	PacketBytes  int64
	HeaderBytes  int
	BufferSlots  int
}

var (
	batchProfileV1 = batchProfile{
		Version: batchVersionLegacy, MaxFiles: 256, MaxFileBytes: 256 * 1024,
		PayloadBytes: 2 * Chunk, PacketBytes: 3 * Chunk, HeaderBytes: maxBatchHeaderBytes, BufferSlots: 16,
	}
	batchProfileV2 = batchProfile{
		Version: batchVersionV2, MaxFiles: 1024, MaxFileBytes: Chunk,
		PayloadBytes: 2 * Chunk, PacketBytes: 3 * Chunk, HeaderBytes: maxBatchHeaderBytes, BufferSlots: 32,
	}
	batchProfileV3 = batchProfile{
		Version: batchVersionV3, MaxFiles: 8192, MaxFileBytes: 4 * Chunk,
		PayloadBytes: 3 * Chunk, PacketBytes: 4 * Chunk, HeaderBytes: maxBatchHeaderBytes, BufferSlots: 32,
	}
	// batchProfileV3Legacy is the receive-side compatibility profile for v3
	// peers built before the compact packet budget was introduced. They may
	// still send up to the old 8 MiB payload / 9 MiB packet limits, so the
	// server must not reject those packets merely because this build sends a
	// smaller packet.
	batchProfileV3Legacy = batchProfile{
		Version: batchVersionV3, MaxFiles: 8192, MaxFileBytes: 4 * Chunk,
		PayloadBytes: 8 * Chunk, PacketBytes: 9 * Chunk, HeaderBytes: maxBatchHeaderBytes, BufferSlots: 16,
	}
)

func batchProfileFor(version int) batchProfile {
	switch {
	case version >= batchVersionV3:
		return batchProfileV3
	case version == batchVersionV2:
		return batchProfileV2
	default:
		return batchProfileV1
	}
}

// batchProfileForRequest selects the server-side limits. v3 keeps the legacy
// upper bounds so an older v3 peer can still send its 8/9 MiB packets and ask
// for a legacy pull packet; this build's client still packs to the compact
// 3/4 MiB budget.
func batchProfileForRequest(r *http.Request) batchProfile {
	version := batchVersionFromRequest(r)
	if version == batchVersionV3 {
		return batchProfileV3Legacy
	}
	return batchProfileFor(version)
}

// batchVersionFor picks the highest batch protocol both peers understand.
func batchVersionFor(capabilities map[string]bool) int {
	if capabilities["batch_v3"] {
		return batchVersionV3
	}
	if capabilities["batch_v2"] {
		return batchVersionV2
	}
	return batchVersionLegacy
}

// batchVersionFromRequest reads the explicit version. A missing version is
// treated as v2 because pre-v2 pull clients omitted it while the old pull
// endpoint always used the v2 limits.
func batchVersionFromRequest(r *http.Request) int {
	if r == nil {
		return batchVersionV2
	}
	raw := r.URL.Query().Get("v")
	if raw == "" {
		// Pre-v2 clients did not send a version on the pull endpoint and the
		// historical server always used the v2 limits there. Treating a missing
		// version as v2 keeps those clients working; v2 is a superset of v1 and
		// the wire format is unchanged.
		return batchVersionV2
	}
	version, err := strconv.Atoi(raw)
	if err != nil {
		return batchVersionLegacy
	}
	if version >= batchVersionV3 {
		return batchVersionV3
	}
	if version == batchVersionV2 {
		return batchVersionV2
	}
	return batchVersionLegacy
}

func batchRoute(version int) string {
	if version <= batchVersionLegacy {
		return "?v=1"
	}
	return "?v=" + strconv.Itoa(version)
}
