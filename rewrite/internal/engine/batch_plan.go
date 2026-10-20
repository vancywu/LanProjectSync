package engine

// maxBatchHeaderBytes bounds the JSON name list inside one transfer packet.
// The payload itself is bounded separately by batchPayloadBytes.
const maxBatchHeaderBytes = Chunk - 4096

// maxConcurrentBatchPacks bounds simultaneous 8 MiB packet construction and
// receiver staging work; large files still use the remaining transfer workers.
const maxConcurrentBatchPacks = 8

// packBatchActions groups small files into bounded packets. A one-file group is
// returned as a single so it still uses the normal upload/download path instead
// of paying batch framing overhead. The input order is preserved.
func packBatchActions(actions []Action, maxFiles int, maxBytes int64, maxHeader int) (packs [][]Action, singles []Action) {
	if maxFiles < 2 {
		maxFiles = 2
	}
	if maxBytes <= 0 {
		maxBytes = batchPayloadBytes
	}
	if maxHeader <= 0 {
		maxHeader = maxBatchHeaderBytes
	}
	current := make([]Action, 0, min(maxFiles, 256))
	var bytes int64
	header := 0
	flush := func() {
		if len(current) == 0 {
			return
		}
		if len(current) == 1 {
			singles = append(singles, current[0])
		} else {
			packs = append(packs, current)
		}
		current = make([]Action, 0, min(maxFiles, 256))
		bytes = 0
		header = 0
	}
	for _, action := range actions {
		if action.After == nil || action.After.Size < 0 || action.After.Size > maxBytes {
			flush()
			singles = append(singles, action)
			continue
		}
		nameBytes := len(action.Path) + 4
		if len(current) > 0 && (len(current) >= maxFiles || bytes+action.After.Size > maxBytes || header+nameBytes > maxHeader) {
			flush()
		}
		current = append(current, action)
		bytes += action.After.Size
		header += nameBytes
	}
	flush()
	return packs, singles
}
