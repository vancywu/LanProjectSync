package engine

// VSSSnapshot describes a private staged copy of one project directory. Current
// builds produce it with StageSourceCopy and set Kind == SnapshotKindStaged.
// The struct name is retained for wire compatibility with peers that serialize
// the same JSON shape.
type VSSSnapshot struct {
	SchemaVersion int     `json:"schema_version,omitempty"`
	ID            string  `json:"id"`
	Kind          string  `json:"kind,omitempty"` // "staged" (the current copy-based kind)
	Device        string  `json:"device"`
	Volume        string  `json:"volume"`
	Project       string  `json:"project"`
	Root          string  `json:"root"`
	Created       float64 `json:"created"`
}

const SnapshotSchemaVersion = 1

// SnapshotKindStaged marks a copy produced by StageSourceCopy. Older "vss"
// records may still appear in stores from previous versions and are dropped on
// load because their shadow copies can no longer be managed.
const SnapshotKindStaged = "staged"

// VSSStorageSummary retains the old state shape for diagnostics and frontend
// compatibility. Copy-based staged sources do not report shadow-copy storage.
type VSSStorageSummary struct {
	Used      int64    `json:"used"`
	Allocated int64    `json:"allocated"`
	Max       int64    `json:"max"`
	Volumes   []string `json:"volumes,omitempty"`
}
