package engine

type Journal struct {
	TemporaryOld    bool    `json:"temporary_old,omitempty"`
	Format          int     `json:"format"`
	ID              string  `json:"id"`
	StageID         string  `json:"stage_id,omitempty"`
	Root            string  `json:"root"`
	State           string  `json:"state"`
	Time            float64 `json:"time"`
	Summary         Metrics `json:"summary"`
	Digest          string  `json:"plan_digest"`
	Applied         int     `json:"applied_count"`
	Bulk            string  `json:"bulk_directory,omitempty"`
	BulkIdentity    string  `json:"bulk_identity,omitempty"`
	BulkSwap        bool    `json:"bulk_swap,omitempty"`
	BulkOldIdentity string  `json:"bulk_old_identity,omitempty"`
}

type Intent struct {
	Action  int      `json:"action"`
	Parents []string `json:"parents"`
}
