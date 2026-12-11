package agentapi

const (
	ListPeers       = "peers.list"
	ListProjects    = "projects.list"
	ListRemoteFiles = "files.list"
	HostMetrics     = "host.metrics"
	SyncPreview     = "sync.preview"
	SyncExecute     = "sync.execute"
	Send            = "send"
	JobStatus       = "job.status"
	JobCancel       = "job.cancel"
	PageSize        = 100
)

type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func desktopUnavailable() *Error {
	return &Error{Code: "DESKTOP_NOT_RUNNING", Message: "请运行 GeneralStore 桌面端并开启 AI 接入"}
}

func desktopRestarted() *Error {
	return &Error{Code: "DESKTOP_RESTARTED", Message: "桌面接入会话已结束，请重新查询"}
}

type PeersInput struct {
	Online *bool `json:"online,omitempty" jsonschema:"Filter by online state"`
	Cursor int   `json:"cursor,omitempty" jsonschema:"Cursor from the previous result"`
}

type Peer struct {
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	Online       bool            `json:"online"`
	Capabilities map[string]bool `json:"capabilities,omitempty"`
}

type PeersOutput struct {
	Peers      []Peer `json:"peers"`
	NextCursor int    `json:"next_cursor,omitempty"`
}

type ProjectsInput struct {
	PeerID string `json:"peer_id,omitempty" jsonschema:"Paired device ID from gs_list_peers"`
	Cursor int    `json:"cursor,omitempty" jsonschema:"Cursor from the previous result"`
}

type Project struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Side           string `json:"side"`
	MappedRemoteID string `json:"mapped_remote_id,omitempty"`
}

type ProjectsOutput struct {
	Projects   []Project `json:"projects"`
	NextCursor int       `json:"next_cursor,omitempty"`
}

type FileCursor struct {
	Offset int `json:"offset"`
	Index  int `json:"index"`
}

type RemoteFilesInput struct {
	PeerID          string      `json:"peer_id" jsonschema:"Paired device ID"`
	RemoteProjectID string      `json:"remote_project_id" jsonschema:"Remote project ID from gs_list_projects"`
	Path            string      `json:"path,omitempty" jsonschema:"Project-relative directory; omit for the project root"`
	Cursor          *FileCursor `json:"cursor,omitempty" jsonschema:"Cursor object from the previous result"`
}

type RemoteFile struct {
	Name     string  `json:"name"`
	Path     string  `json:"path"`
	Kind     string  `json:"kind"`
	Size     int64   `json:"size"`
	Modified float64 `json:"modified"`
}

type RemoteFilesOutput struct {
	Path       string       `json:"path"`
	Entries    []RemoteFile `json:"entries"`
	NextCursor *FileCursor  `json:"next_cursor,omitempty"`
}

type MetricsInput struct {
	PeerID string `json:"peer_id" jsonschema:"Paired device ID"`
}

type MetricsOutput struct {
	CPUPercent      float64 `json:"cpu_percent"`
	MemoryUsed      uint64  `json:"memory_used_bytes"`
	MemoryTotal     uint64  `json:"memory_total_bytes"`
	DiskUsed        uint64  `json:"disk_used_bytes"`
	DiskTotal       uint64  `json:"disk_total_bytes"`
	NetworkRxPerSec float64 `json:"network_rx_bytes_per_second"`
	NetworkTxPerSec float64 `json:"network_tx_bytes_per_second"`
}

type SyncPreviewInput struct {
	PeerID          string   `json:"peer_id" jsonschema:"Paired device ID"`
	LocalProjectID  string   `json:"local_project_id" jsonschema:"Allowed local project ID"`
	RemoteProjectID string   `json:"remote_project_id" jsonschema:"Allowed remote project ID"`
	Direction       string   `json:"direction" jsonschema:"Sync direction: push or pull"`
	Selections      []string `json:"selections,omitempty" jsonschema:"Project-relative paths to include; omit for the entire project"`
	Exclusions      []string `json:"exclusions,omitempty" jsonschema:"Project-relative paths to exclude"`
	Mirror          bool     `json:"mirror,omitempty" jsonschema:"Include mirror deletions in the preview"`
}

type JobInput struct {
	JobID  string `json:"job_id" jsonschema:"Job ID returned in this session"`
	Cursor int    `json:"cursor,omitempty" jsonschema:"Result cursor returned by gs_job_status"`
}

type SyncExecuteInput struct {
	PreviewID string `json:"preview_id" jsonschema:"Ready sync preview ID from this session"`
	RequestID string `json:"request_id" jsonschema:"32 lowercase hexadecimal characters, reused when retrying the same request"`
}

type SendInput struct {
	PeerID         string `json:"peer_id" jsonschema:"Paired destination device ID"`
	LocalProjectID string `json:"local_project_id" jsonschema:"Local source project allowed for standalone sends"`
	Path           string `json:"path" jsonschema:"Project-relative file or directory to send"`
	RequestID      string `json:"request_id" jsonschema:"32 lowercase hexadecimal characters, reused when retrying the same request"`
}

type JobAccepted struct {
	JobID string `json:"job_id"`
}

const (
	JobPreparing       = "preparing"
	JobLocalConfirm    = "pending_local_confirmation"
	JobPeerApproval    = "waiting_peer_approval"
	JobTransferring    = "transferring"
	JobPaused          = "paused"
	JobApplying        = "applying"
	JobInterrupted     = "interrupted"
	JobCancelRequested = "cancel_requested"
	JobCompleted       = "completed"
	JobPartial         = "partial"
	JobRejected        = "rejected"
	JobCancelled       = "cancelled"
	JobFailed          = "failed"
	JobExpired         = "expired"
)

type JobOutput struct {
	JobID     string             `json:"job_id"`
	RequestID string             `json:"request_id,omitempty"`
	State     string             `json:"state"`
	Phase     string             `json:"phase,omitempty"`
	Done      int64              `json:"done"`
	Total     int64              `json:"total"`
	Preview   *SyncPreviewResult `json:"preview,omitempty"`
	Error     *Error             `json:"error,omitempty"`
	Result    *JobResult         `json:"result,omitempty"`
}

type JobResult struct {
	OK         int              `json:"ok"`
	Failed     int              `json:"failed"`
	Skipped    int              `json:"skipped"`
	NotRun     int              `json:"not_run"`
	CanResume  bool             `json:"can_resume,omitempty"`
	Entries    []JobResultEntry `json:"entries,omitempty"`
	NextCursor int              `json:"next_cursor,omitempty"`
}

type JobResultEntry struct {
	Path  string `json:"path"`
	Op    string `json:"op,omitempty"`
	State string `json:"state"`
}

type SyncPreviewResult struct {
	PreviewID       string          `json:"preview_id"`
	ExpiresAt       string          `json:"expires_at"`
	PeerID          string          `json:"peer_id"`
	LocalProjectID  string          `json:"local_project_id"`
	RemoteProjectID string          `json:"remote_project_id"`
	Direction       string          `json:"direction"`
	Mirror          bool            `json:"mirror"`
	Summary         PreviewSummary  `json:"summary"`
	SampleActions   []PreviewAction `json:"sample_actions"`
}

type PreviewSummary struct {
	New        int   `json:"new"`
	Overwrite  int   `json:"overwrite"`
	Delete     int   `json:"delete"`
	Mkdir      int   `json:"mkdir"`
	Skipped    int   `json:"skipped"`
	TotalBytes int64 `json:"total_bytes"`
}

type PreviewAction struct {
	Op     string `json:"op"`
	Status string `json:"status"`
	Path   string `json:"path"`
	Size   int64  `json:"size"`
}
