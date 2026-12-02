package engine

import (
	"encoding/json"
	"path"
	"sort"
)

// batchNameBytes returns the space one path occupies in the JSON name table.
// The table is an ordinary JSON string array, so quotes, backslashes and
// control characters are escaped and can take up to six bytes in the encoded
// form. Estimating with len(path) can undercount them, letting a bin pass its
// size check and then fail the final exact JSON check; for simple names it can
// overcount and split a bin that still fits. The extra byte reserves the comma
// between adjacent array entries; the closing array bytes are accounted for
// once per bin. The exact json.Marshal check after bin placement stays
// authoritative.
func batchNameBytes(path string) int {
	encoded, err := json.Marshal(path)
	if err != nil {
		// A Go string always marshals; keep the fallback conservative if that
		// invariant ever changes.
		return len(path)*6 + 4
	}
	return len(encoded) + 1
}

// packBatchActions groups small files into bounded, byte-balanced packets.
// The previous implementation filled packets in path order, which left the
// last packet tiny and made the first packets much larger than the rest. A
// longest-processing-time (LPT) placement keeps packet transfer times close
// while still respecting the file, payload and JSON-header limits.
//
// targetPacks is a soft target. More bins are created when the hard limits
// require it, and one-file bins are returned as singles so they use the normal
// upload/download path without batch framing.
func packBatchActions(actions []Action, maxFiles int, maxBytes int64, maxHeader, targetPacks int) (packs [][]Action, singles []Action) {
	if maxFiles < 2 {
		maxFiles = 2
	}
	if maxBytes <= 0 {
		maxBytes = batchProfileV2.PayloadBytes
	}
	if maxHeader <= 0 {
		maxHeader = batchProfileV2.HeaderBytes
	}
	type indexedAction struct {
		action    Action
		index     int
		nameBytes int
	}
	work := make([]indexedAction, 0, len(actions))
	singleWork := make([]indexedAction, 0)
	for index, action := range actions {
		item := indexedAction{action: action, index: index, nameBytes: batchNameBytes(action.Path)}
		if action.After == nil || action.After.Size < 0 || action.After.Size > maxBytes || item.nameBytes+1 > maxHeader {
			singleWork = append(singleWork, item)
			continue
		}
		work = append(work, item)
	}
	if len(work) > 0 {
		desired := targetPacks
		if desired < 1 {
			desired = (len(work) + maxFiles - 1) / maxFiles
		}
		// Do not split a small tree into many tiny packets: packet framing and
		// gzip minimum-size checks would make the transfer slower. A packet
		// target of roughly 512 KiB keeps compression useful while still
		// spreading large trees across workers.
		totalBytes := int64(0)
		for _, item := range work {
			totalBytes += item.action.After.Size
		}
		if totalBytes > 0 {
			const minTargetBytes = int64(512 * 1024)
			byBytes := int((totalBytes + minTargetBytes - 1) / minTargetBytes)
			desired = min(desired, max(1, byBytes))
		}
		byPayload := int((totalBytes + maxBytes - 1) / maxBytes)
		byFiles := (len(work) + maxFiles - 1) / maxFiles
		desired = max(desired, byPayload, byFiles)
		// Never create more bins than pairs: a one-file bin is a single and
		// would not use the batch path at all.
		desired = min(max(1, desired), max(1, len(work)/2))
		type bin struct {
			items  []indexedAction
			bytes  int64
			header int
		}
		bins := make([]bin, desired)
		directoryBin := make(map[string]int)
		averageBytes := (totalBytes + int64(desired) - 1) / int64(desired)
		directoryBytes := min(maxBytes, averageBytes+max(64*1024, averageBytes/8))
		directoryFiles := min(maxFiles, max(32, (len(work)+desired-1)/desired+16))
		// Largest first is the standard LPT heuristic: place the expensive
		// files on the least-loaded bin while all bins are still empty enough
		// to absorb them evenly.
		sort.SliceStable(work, func(i, j int) bool {
			if work[i].action.After.Size != work[j].action.After.Size {
				return work[i].action.After.Size > work[j].action.After.Size
			}
			return work[i].index < work[j].index
		})
		for _, item := range work {
			best := -1
			dir := path.Dir(item.action.Path)
			if i, ok := directoryBin[dir]; dir != "." && ok && len(bins[i].items) < directoryFiles && bins[i].bytes+item.action.After.Size <= directoryBytes && bins[i].header+item.nameBytes+1 <= maxHeader {
				best = i
			}
			if best < 0 {
				for i := range bins {
					if len(bins[i].items) >= maxFiles || bins[i].bytes+item.action.After.Size > maxBytes || bins[i].header+item.nameBytes+1 > maxHeader {
						continue
					}
					if best < 0 || bins[i].bytes < bins[best].bytes || bins[i].bytes == bins[best].bytes && len(bins[i].items) < len(bins[best].items) {
						best = i
					}
				}
			}
			if best < 0 {
				// The target is soft. A hard file/size/header limit wins over
				// keeping the requested packet count.
				bins = append(bins, bin{})
				best = len(bins) - 1
			}
			bins[best].items = append(bins[best].items, item)
			bins[best].bytes += item.action.After.Size
			bins[best].header += item.nameBytes
			if dir != "." {
				directoryBin[dir] = best
			}
		}
		for i := range bins {
			if len(bins[i].items) == 0 {
				continue
			}
			sort.SliceStable(bins[i].items, func(a, b int) bool {
				return bins[i].items[a].index < bins[i].items[b].index
			})
		}
		sort.SliceStable(bins, func(i, j int) bool {
			if len(bins[i].items) == 0 {
				return false
			}
			if len(bins[j].items) == 0 {
				return true
			}
			return bins[i].items[0].index < bins[j].items[0].index
		})
		for i := range bins {
			if len(bins[i].items) == 0 {
				continue
			}
			if len(bins[i].items) == 1 {
				singleWork = append(singleWork, bins[i].items[0])
				continue
			}
			names := make([]string, len(bins[i].items))
			group := make([]Action, len(bins[i].items))
			for j, item := range bins[i].items {
				names[j] = item.action.Path
				group[j] = item.action
			}
			header, err := json.Marshal(names)
			if err != nil || len(header) > maxHeader {
				// A pathological JSON escaping case is safer as singles than
				// as a packet that the peer will reject after it is built.
				singleWork = append(singleWork, bins[i].items...)
				continue
			}
			packs = append(packs, group)
		}
	}
	// Keep singles in source order for deterministic scheduling and tests.
	sort.SliceStable(singleWork, func(i, j int) bool { return singleWork[i].index < singleWork[j].index })
	for _, item := range singleWork {
		singles = append(singles, item.action)
	}
	return packs, singles
}
