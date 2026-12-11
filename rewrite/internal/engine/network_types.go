package engine

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"sync"
	"time"

	"lanprojectsync/internal/terminal"
)

const InitiatorAgent = "agent"

type Request struct {
	AutoToken   string   `json:"auto_approval_token,omitempty"`
	Initiator   string   `json:"initiator,omitempty"`
	Direction   string   `json:"direction"`
	Project     string   `json:"project,omitempty"`
	Kind        string   `json:"kind,omitempty"`
	Filename    string   `json:"filename,omitempty"`
	Directory   string   `json:"directory_name,omitempty"`
	Requester   string   `json:"requester"`
	RequesterID string   `json:"requester_id"`
	RequestID   string   `json:"request_id"`
	PlanFormat  string   `json:"plan_format,omitempty"`
	Fast        bool     `json:"fast_send"`
	Resume      bool     `json:"resume,omitempty"`
	Plan        Plan     `json:"plan"`
	Excludes    []string `json:"excludes"`
}

type Job struct {
	BackupEnabled bool
	AutoApproved  bool
	Resumable     bool
	ID            string
	Req           Request
	State         string
	Message       string
	Grant         string
	// ResumeGrant is the grant that was valid before the receiver approved a
	// resume and rotated the active grant. Keeping it lets a sender that
	// crashed between approval and /resume-info retry idempotently instead of
	// being told that the session has expired.
	ResumeGrant  string
	Root         string
	Created      float64
	Touched      time.Time
	Ctx          context.Context
	Cancel       context.CancelFunc
	Locks        []string
	Busy         int
	Applying     bool
	Batches      int
	Delta        bool
	Compressed   bool
	Active       map[string]bool
	Verified     map[string]string
	Copy         map[string]*Entry
	SourceStamps map[string]string
	RangeStates  map[string]*parallelChunkState
	RangeActive  map[string]map[int64]bool
	Progress     Progress
	Summary      Metrics
	Skip         []string
	Results      []ActionResult
	ResultPlan   Plan
	PausedBy     string
	Cancels      map[string]context.CancelFunc
}

func Terminal(state string) bool {
	return state == "complete" || state == "failed" || state == "rejected" || state == "cancelled" || state == "expired"
}

type JobView struct {
	CanAuthorize bool         `json:"can_authorize,omitempty"`
	AutoApproved bool         `json:"auto_approved,omitempty"`
	Initiator    string       `json:"initiator,omitempty"`
	Outgoing     bool         `json:"outgoing,omitempty"`
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	State        string       `json:"state"`
	Message      string       `json:"message"`
	Kind         string       `json:"kind"`
	Direction    string       `json:"direction"`
	Requester    string       `json:"requester"`
	Created      float64      `json:"created"`
	Summary      Metrics      `json:"summary"`
	ResultCounts ResultCounts `json:"result_counts"`
	Progress     Progress     `json:"progress"`
	PausedBy     string       `json:"paused_by,omitempty"`
	CanResume    bool         `json:"can_resume,omitempty"`
}

type Service struct {
	Mu                sync.Mutex
	ResumeStoreMu     sync.Mutex
	Data              string
	Config            *Config
	Cache             *Cache
	Completed         []JobView
	Jobs              map[string]*Job
	Locks             map[string]bool
	Peers             map[string]Peer
	Closed            map[string]map[string]bool
	Nonces            map[string]time.Time
	AuthFailures      map[string]authFailure
	Key               []byte
	Fingerprint       string
	Listener          net.Listener
	Server            *http.Server
	TLSConfig         *tls.Config
	Notify            func(string, any)
	Progress          Progress
	UDP               *net.UDPConn
	ctx               context.Context
	cancel            context.CancelFunc
	Legacy            string
	Reconfiguring     bool
	Scanning          int
	Updates           UpdateProvider
	JobSlots          chan struct{}
	BatchSlots        chan struct{}
	DataSlots         chan struct{}
	MetricsSlots      chan struct{}
	RemoteTerminal    *terminal.Manager
	HostMetrics       MetricsProvider
	historyMu         sync.Mutex
	completedSeq      uint64
	writtenHistorySeq uint64
}

// MetricsProvider is implemented by the host monitor package. Keeping it as an
// interface avoids coupling the transport layer to platform-specific counters.
type MetricsProvider interface {
	Snapshot() (any, error)
}

func (s *Service) SetMetrics(provider MetricsProvider) {
	s.Mu.Lock()
	s.HostMetrics = provider
	s.Mu.Unlock()
}

type UpdateProvider interface {
	UpdateManifest(string) ([]byte, bool)
	ReadUpdateChunk(string, string, int) ([]byte, error)
}

func (s *Service) SetTerminal(manager *terminal.Manager) {
	s.Mu.Lock()
	s.RemoteTerminal = manager
	s.Mu.Unlock()
}

type authFailure struct {
	Started      time.Time
	BlockedUntil time.Time
	Count        int
}

const (
	maxActiveConnections  = 256
	maxRememberedNonces   = 250_000
	maxAuthFailureHosts   = 2_048
	maxAuthFailures       = 8
	nonceLifetime         = 130 * time.Second
	authFailureWindow     = time.Minute
	authBlockDuration     = time.Minute
	maxJSONBody           = int64(1 << 30)
	maxPendingPlanEntries = int64(6_000_000)
)
