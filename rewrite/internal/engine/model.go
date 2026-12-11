package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const Port = 47831
const DiscoveryPort = 47832
const Chunk = 1024 * 1024

const (
	DefaultParallelFiles = 32
	MaxParallelFiles     = 32
)

var ErrCancelled = errors.New("操作已取消")
var ErrPaused = errors.New("传输已暂停")
var ErrPeerDisconnected = errors.New("与对端的连接已断开")
var ErrPairingRequired = errors.New("配对码不一致，请输入对方设备的配对码")
var ErrPeerCertificateChanged = errors.New("设备证书已变化，请重新连接")

// randRead 默认是 crypto/rand.Read；测试里替换成会失败的实现，用来验证降级路径。
var randRead = rand.Read

// ID 返回 128 位随机标识，用作任务号、随机数与一次性令牌。
//
// 随机源不可用时返回空串而不是 panic：这是 GUI 程序，panic 等于闪退，
// 用户拿不到任何提示。空串在协议层会被长度校验和签名比对挡住，最终表现为
// 一条正常的失败信息，而不是无声崩溃。
func ID() string {
	b := make([]byte, 16)
	if _, e := randRead(b); e != nil {
		return ""
	}
	return hex.EncodeToString(b)
}

type Entry struct {
	Kind  string    `json:"kind"`
	Size  int64     `json:"size"`
	SHA   *[32]byte `json:"sha256"`
	MTime int64     `json:"mtime_ns"`
}

// NTFS stores times in 100 ns units. Use that precision in new manifests so
// a file received from APFS does not look changed on the next quick scan.
func manifestMTime(t time.Time) int64 {
	return t.Truncate(100 * time.Nanosecond).UnixNano()
}

func matchesManifestMTime(t time.Time, expected int64) bool {
	return t.UnixNano() == expected || manifestMTime(t) == expected
}

func appendEntryFast(buf []byte, e *Entry) []byte {
	if e.Kind == "dir" {
		return append(buf, `{"kind":"dir"}`...)
	}
	buf = append(buf, `{"kind":"file","size":`...)
	buf = strconv.AppendInt(buf, e.Size, 10)
	buf = append(buf, `,"sha256":`...)
	if e.SHA == nil {
		buf = append(buf, "null"...)
	} else {
		var digest [64]byte
		hex.Encode(digest[:], e.SHA[:])
		buf = append(buf, '"')
		buf = append(buf, digest[:]...)
		buf = append(buf, '"')
	}
	buf = append(buf, `,"mtime_ns":`...)
	buf = strconv.AppendInt(buf, e.MTime, 10)
	buf = append(buf, '}')
	return buf
}

func appendEntryJSON(buf []byte, e *Entry) ([]byte, error) {
	if e == nil {
		return append(buf, "null"...), nil
	}
	if e.Kind == "file" || e.Kind == "dir" {
		return appendEntryFast(buf, e), nil
	}
	var sha *string
	if e.SHA != nil {
		value := hex.EncodeToString(e.SHA[:])
		sha = &value
	}
	data, err := json.Marshal(struct {
		Kind  string  `json:"kind"`
		Size  int64   `json:"size"`
		SHA   *string `json:"sha256"`
		MTime int64   `json:"mtime_ns"`
	}{e.Kind, e.Size, sha, e.MTime})
	if err != nil {
		return nil, err
	}
	return append(buf, data...), nil
}

func (e Entry) MarshalJSON() ([]byte, error) {
	if e.Kind == "file" || e.Kind == "dir" {
		return appendEntryFast(nil, &e), nil
	}
	return appendEntryJSON(nil, &e)
}

func (e *Entry) UnmarshalJSON(data []byte) error {
	var value struct {
		Kind  string          `json:"kind"`
		Size  int64           `json:"size"`
		SHA   json.RawMessage `json:"sha256"`
		MTime int64           `json:"mtime_ns"`
	}
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	e.Kind, e.Size, e.MTime = value.Kind, value.Size, value.MTime
	e.SHA = nil
	if len(value.SHA) != 0 && string(value.SHA) != "null" {
		var encoded string
		if err := json.Unmarshal(value.SHA, &encoded); err != nil {
			return err
		}
		hash, ok := decodeHash(encoded)
		if !ok {
			return fmt.Errorf("文件校验值无效")
		}
		e.SHA = &hash
	}
	return nil
}
func (e Entry) Hash() string {
	if e.SHA == nil {
		return ""
	}
	return hex.EncodeToString(e.SHA[:])
}
func HashPtr(s string) *[32]byte {
	hash, ok := decodeHash(s)
	if !ok {
		return nil
	}
	return &hash
}

func decodeHash(encoded string) ([32]byte, bool) {
	var hash [32]byte
	if len(encoded) != 64 {
		return hash, false
	}
	for i := range hash {
		hi, okHi := hexNibble(encoded[i*2])
		lo, okLo := hexNibble(encoded[i*2+1])
		if !okHi || !okLo {
			return [32]byte{}, false
		}
		hash[i] = hi<<4 | lo
	}
	return hash, true
}

func hexNibble(value byte) (byte, bool) {
	switch {
	case value >= '0' && value <= '9':
		return value - '0', true
	case value >= 'a' && value <= 'f':
		return value - 'a' + 10, true
	case value >= 'A' && value <= 'F':
		return value - 'A' + 10, true
	default:
		return 0, false
	}
}

type Manifest map[string]Entry
type Action struct {
	Path   string `json:"path"`
	Op     string `json:"op"`
	Before *Entry `json:"before"`
	After  *Entry `json:"after"`
}
type Plan struct {
	Quick      bool     `json:"quick,omitempty"`
	NoBulk     bool     `json:"no_bulk,omitempty"`
	Source     Manifest `json:"source"`
	Target     Manifest `json:"target"`
	Selections []string `json:"selections"`
	Exclusions []string `json:"exclusions,omitempty"`
	Mirror     bool     `json:"mirror"`
	// Skipped contains link and reserved-name paths that were left out of both
	// manifests. Actions under these paths must not be planned, applied, or
	// mirror-deleted. The field is additive for wire compatibility.
	Skipped []string `json:"skipped,omitempty"`
	Actions []Action `json:"actions"`
}
type Metrics struct {
	Copy   int   `json:"copy"`
	Mkdir  int   `json:"mkdir"`
	Delete int   `json:"delete"`
	Bytes  int64 `json:"bytes"`
}

func Summary(p Plan) Metrics {
	var s Metrics
	const maxInt64 = int64(1<<63 - 1)
	for _, a := range p.Actions {
		switch a.Op {
		case "copy":
			s.Copy++
			if a.After == nil || a.After.Size <= 0 {
				continue
			}
			if a.After.Size > maxInt64-s.Bytes {
				s.Bytes = maxInt64
			} else {
				s.Bytes += a.After.Size
			}
		case "mkdir":
			s.Mkdir++
		case "delete":
			s.Delete++
		}
	}
	return s
}

type Project struct {
	Name      string   `json:"name"`
	Path      string   `json:"path"`
	Excludes  []string `json:"excludes"`
	FileWrite bool     `json:"file_write,omitempty"`
}

// AutoSync is the deliberately small automation profile for one local project.
// It is keyed by project ID and reuses the normal scan/plan/transfer pipeline;
// no second synchronization engine exists.
type AutoSync struct {
	Enabled      bool    `json:"enabled"`
	Watch        bool    `json:"watch"`
	Schedule     string  `json:"schedule"` // "", "15m", "1h", "daily"
	Time         string  `json:"time"`     // HH:MM for daily
	Direction    string  `json:"direction"`
	Mirror       bool    `json:"mirror"`
	PeerID       string  `json:"peer_id"`
	PeerName     string  `json:"peer_name"`
	PeerAddress  string  `json:"peer_address"`
	RemoteID     string  `json:"remote_id"`
	RemoteName   string  `json:"remote_name"`
	LastRun      float64 `json:"last_run"`
	LastSuccess  float64 `json:"last_success"`
	LastResult   string  `json:"last_result"`
	LastError    string  `json:"last_error"`
	ConflictKeep bool    `json:"conflict_keep"` // keep a local conflict copy before a pull
}

type AgentSyncGrant struct {
	PeerID          string `json:"peer_id"`
	LocalProjectID  string `json:"local_project_id"`
	RemoteProjectID string `json:"remote_project_id"`
	Mirror          bool   `json:"mirror,omitempty"`
}

type AgentSendGrant struct {
	PeerID         string `json:"peer_id"`
	LocalProjectID string `json:"local_project_id"`
}

type AgentConfig struct {
	Enabled       bool                `json:"enabled"`
	LocalProjects []string            `json:"local_projects,omitempty"`
	Peers         map[string][]string `json:"peers,omitempty"`
	Excludes      []string            `json:"excludes,omitempty"`
	PushEnabled   bool                `json:"push_enabled,omitempty"`
	PushGrants    []AgentSyncGrant    `json:"push_grants,omitempty"`
	PullEnabled   bool                `json:"pull_enabled,omitempty"`
	PullGrants    []AgentSyncGrant    `json:"pull_grants,omitempty"`
	SendEnabled   bool                `json:"send_enabled,omitempty"`
	SendGrants    []AgentSendGrant    `json:"send_grants,omitempty"`
}

type Config struct {
	Agent              AgentConfig                  `json:"agent,omitzero"`
	SyncAuthorizations map[string]SyncAuthorization `json:"sync_authorizations,omitempty"`
	AutoSync           map[string]AutoSync          `json:"auto_sync,omitempty"`
	ID                 string                       `json:"id"`
	Name               string                       `json:"name"`
	Code               string                       `json:"code"`
	Port               int                          `json:"port"`
	Parallel           int                          `json:"parallel_files"`
	BackupEnabled      bool                         `json:"backup_enabled"`
	FullCheck          bool                         `json:"full_check"`
	ResumeEnabled      bool                         `json:"resume_enabled"`
	Projects           map[string]Project           `json:"projects"`
	Peers              []string                     `json:"peers"`
	Favorites          []string                     `json:"favorites"`
	DeviceIDs          map[string]string            `json:"device_ids"`
	DeviceNames        map[string]string            `json:"device_names"`
	PeerPins           map[string]string            `json:"peer_pins,omitempty"`
	PeerSeen           map[string]float64           `json:"peer_seen,omitempty"`
	Mappings           map[string]map[string]string `json:"mappings"`
	Custom             bool                         `json:"parallel_files_custom"`
}

func LoadConfig(data, legacy string) (Config, error) {
	hostname, _ := os.Hostname()
	c := Config{ID: ID(), Name: hostname, Code: ID(), Port: Port, Parallel: DefaultParallelFiles, Projects: map[string]Project{}, AutoSync: map[string]AutoSync{}, Peers: []string{}, Favorites: []string{}, DeviceNames: map[string]string{}, PeerPins: map[string]string{}, DeviceIDs: map[string]string{}, PeerSeen: map[string]float64{}, Mappings: map[string]map[string]string{}}
	p := filepath.Join(data, "settings.json")
	raw, e := os.ReadFile(p)
	if os.IsNotExist(e) && legacy != "" {
		raw, e = os.ReadFile(filepath.Join(legacy, "settings.json"))
	}
	if e == nil {
		if e = json.Unmarshal(raw, &c); e != nil {
			// AtomicJSON keeps one previous settings.json. Recover from it and
			// preserve the damaged file instead of refusing to start.
			if backup, readErr := os.ReadFile(p + ".bak"); readErr == nil {
				var recovered Config
				if json.Unmarshal(backup, &recovered) == nil {
					_ = os.Rename(p, fmt.Sprintf("%s.corrupt-%d", p, time.Now().Unix()))
					c = recovered
					e = nil
				}
			}
			if e != nil {
				return c, e
			}
		}
	} else if !os.IsNotExist(e) {
		return c, e
	}
	if c.Projects == nil {
		c.Projects = map[string]Project{}
	}
	if c.AutoSync == nil {
		c.AutoSync = map[string]AutoSync{}
	}
	if c.DeviceNames == nil {
		c.DeviceNames = map[string]string{}
	}
	if c.PeerPins == nil {
		c.PeerPins = map[string]string{}
	}
	if c.DeviceIDs == nil {
		c.DeviceIDs = map[string]string{}
	}
	if c.PeerSeen == nil {
		c.PeerSeen = map[string]float64{}
	}
	for id, p := range c.Projects {
		if p.Excludes == nil {
			p.Excludes = []string{}
			c.Projects[id] = p
		}
	}
	if c.Mappings == nil {
		c.Mappings = map[string]map[string]string{}
	}
	if code := strings.TrimSpace(c.Code); len(code) < 16 || len(code) > 128 {
		c.Code = ID()
	} else {
		c.Code = code
	}
	// Older default configurations used 16. A custom setting is preserved,
	// while untouched installs move to the new default maximum.
	if !c.Custom && c.Parallel < DefaultParallelFiles {
		c.Parallel = DefaultParallelFiles
	}
	if c.Parallel < 1 || c.Parallel > MaxParallelFiles {
		c.Parallel = DefaultParallelFiles
	}
	if c.Port < 1024 || c.Port > 65535 {
		c.Port = Port
	}
	// Older builds accumulated one saved address per DHCP lease. Collapse them
	// on load so the overview never starts with dead duplicate rows.
	NormalizeSavedPeers(&c)
	return c, AtomicJSON(p, c)
}

// AtomicBytes persists raw encoded JSON bytes via fsync and atomic rename.
func AtomicBytes(path string, b []byte) error {
	var e error
	if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".lps-json-*")
	if e != nil {
		return e
	}
	name := f.Name()
	defer os.Remove(name)
	if _, e = f.Write(b); e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	if filepath.Base(path) == "settings.json" {
		// Keep the last good copy for the corruption recovery in LoadConfig.
		if previous, readErr := os.ReadFile(path); readErr == nil {
			_ = os.WriteFile(path+".bak", previous, 0600)
		}
	}
	return replaceFile(name, path)
}

func AtomicJSON(path string, v any) error {
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	return AtomicBytes(path, b)
}

type Progress struct {
	TaskID  string  `json:"task_id,omitempty"`
	Phase   string  `json:"phase"`
	Done    int64   `json:"done"`
	Total   int64   `json:"total"`
	Path    string  `json:"path"`
	Speed   float64 `json:"speed"`
	ETA     float64 `json:"eta,omitempty"`
	Updated float64 `json:"updated,omitempty"`
	Age     float64 `json:"age,omitempty"`
	// Scheduling is present only while a multi-path transfer runs. It is
	// advisory telemetry: dropping it must never affect the transfer itself.
	Scheduling *SchedulingStatus `json:"scheduling,omitempty"`
}
type Reporter func(Progress)

func ShareableProgress(phase string) bool {
	switch phase {
	case "walk", "files", "backup", "verify", "transfer", "apply", "apply-wait":
		return true
	default:
		return false
	}
}

func Report(report Reporter, phase string, done, total int64, path string) {
	if report != nil {
		report(Progress{Phase: phase, Done: done, Total: total, Path: path})
	}
}
func ContextError(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ErrCancelled
	default:
		return nil
	}
}

type Peer struct {
	ID             string  `json:"id"`
	Name           string  `json:"name"`
	Host           string  `json:"host"`
	Port           int     `json:"port"`
	Address        string  `json:"address"`
	Seen           float64 `json:"seen"`
	Verified       bool    `json:"verified"`
	Connected      bool    `json:"connected"`
	Session        string  `json:"session,omitempty"`
	Favorite       bool    `json:"favorite"`
	ConnectionSeen float64 `json:"connection_seen,omitempty"`
	// AddressSeen is when the current Address was first observed. It lets the
	// app replace a saved address only after the device has consistently
	// announced the same new address, not while multi-homed announcements
	// alternate between interfaces.
	AddressSeen float64 `json:"address_seen,omitempty"`
}
type NetworkPath struct {
	InterfaceIndex int    `json:"interface_index"`
	InterfaceName  string `json:"interface_name"`
	Address        string `json:"address"`
	Prefix         string `json:"prefix"`
	// Wireless is advisory metadata for multipath scheduling. It is reported
	// by new peers and can also be inferred from the interface name.
	Wireless bool `json:"wireless,omitempty"`
	// SpeedBits is the negotiated link speed in bits per second. It is only a
	// scheduling prior (Wi-Fi and shared links deliver less in practice);
	// measured throughput replaces it as soon as samples arrive.
	SpeedBits int64 `json:"speed_bits,omitempty"`
}
type Info struct {
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	Projects     []RemoteProject `json:"projects"`
	Parallel     int             `json:"parallel_files"`
	Capabilities map[string]bool `json:"capabilities"`
	NetworkPaths []NetworkPath   `json:"network_paths,omitempty"`
}
type RemoteProject struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Excludes  []string `json:"excludes"`
	FileWrite bool     `json:"file_write,omitempty"`
}

func Now() float64 { return float64(time.Now().UnixNano()) / 1e9 }

type throttle struct {
	mu   sync.Mutex
	last time.Time
}

func (t *throttle) allow(final bool) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if final || time.Since(t.last) >= 100*time.Millisecond {
		t.last = time.Now()
		return true
	}
	return false
}
