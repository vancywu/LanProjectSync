package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const Port = 47831
const DiscoveryPort = 47832
const Chunk = 1024 * 1024

var ErrCancelled = errors.New("操作已取消")
var ErrPairingRequired = errors.New("配对码不一致，请输入对方设备的配对码")

func ID() string {
	b := make([]byte, 16)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b)
}

type Entry struct {
	Kind  string  `json:"kind"`
	Size  int64   `json:"size"`
	SHA   *string `json:"sha256"`
	MTime int64   `json:"mtime_ns"`
}

func (e Entry) MarshalJSON() ([]byte, error) {
	if e.Kind == "dir" {
		return []byte(`{"kind":"dir"}`), nil
	}
	type plain Entry
	return json.Marshal(plain(e))
}
func (e Entry) Hash() string {
	if e.SHA == nil {
		return ""
	}
	return *e.SHA
}
func HashPtr(s string) *string { return &s }

type Manifest map[string]Entry
type Action struct {
	Path   string `json:"path"`
	Op     string `json:"op"`
	Before *Entry `json:"before"`
	After  *Entry `json:"after"`
}
type Plan struct {
	Source     Manifest `json:"source"`
	Target     Manifest `json:"target"`
	Selections []string `json:"selections"`
	Mirror     bool     `json:"mirror"`
	Actions    []Action `json:"actions"`
}
type Metrics struct {
	Copy   int   `json:"copy"`
	Mkdir  int   `json:"mkdir"`
	Delete int   `json:"delete"`
	Bytes  int64 `json:"bytes"`
}

func Summary(p Plan) Metrics {
	var s Metrics
	for _, a := range p.Actions {
		switch a.Op {
		case "copy":
			s.Copy++
			s.Bytes += a.After.Size
		case "mkdir":
			s.Mkdir++
		case "delete":
			s.Delete++
		}
	}
	return s
}

type Project struct {
	Name     string   `json:"name"`
	Path     string   `json:"path"`
	Excludes []string `json:"excludes"`
}
type Config struct {
	ID          string                       `json:"id"`
	Name        string                       `json:"name"`
	Code        string                       `json:"code"`
	Port        int                          `json:"port"`
	Parallel    int                          `json:"parallel_files"`
	Projects    map[string]Project           `json:"projects"`
	Peers       []string                     `json:"peers"`
	Favorites   []string                     `json:"favorites"`
	DeviceIDs   map[string]string            `json:"device_ids"`
	DeviceNames map[string]string            `json:"device_names"`
	Mappings    map[string]map[string]string `json:"mappings"`
	Custom      bool                         `json:"parallel_files_custom"`
}

func LoadConfig(data, legacy string) (Config, error) {
	hostname, _ := os.Hostname()
	c := Config{ID: ID(), Name: hostname, Code: ID(), Port: Port, Parallel: 16, Projects: map[string]Project{}, Peers: []string{}, Favorites: []string{}, DeviceNames: map[string]string{}, Mappings: map[string]map[string]string{}}
	p := filepath.Join(data, "settings.json")
	raw, e := os.ReadFile(p)
	if os.IsNotExist(e) && legacy != "" {
		raw, e = os.ReadFile(filepath.Join(legacy, "settings.json"))
	}
	if e == nil {
		if e = json.Unmarshal(raw, &c); e != nil {
			return c, e
		}
	} else if !os.IsNotExist(e) {
		return c, e
	}
	if c.Projects == nil {
		c.Projects = map[string]Project{}
	}
	if c.DeviceNames == nil {
		c.DeviceNames = map[string]string{}
	}
	if c.DeviceIDs == nil {
		c.DeviceIDs = map[string]string{}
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
	if c.Parallel < 1 || c.Parallel > 16 {
		c.Parallel = 16
	}
	if c.Port < 1024 || c.Port > 65535 {
		c.Port = Port
	}
	return c, AtomicJSON(p, c)
}
func AtomicJSON(path string, v any) error {
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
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
	return replaceFile(name, path)
}

type Progress struct {
	TaskID  string  `json:"task_id,omitempty"`
	Phase   string  `json:"phase"`
	Done    int64   `json:"done"`
	Total   int64   `json:"total"`
	Path    string  `json:"path"`
	Speed   float64 `json:"speed"`
	Updated float64 `json:"updated,omitempty"`
	Age     float64 `json:"age,omitempty"`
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
}
type Info struct {
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	Projects     []RemoteProject `json:"projects"`
	Parallel     int             `json:"parallel_files"`
	Capabilities map[string]bool `json:"capabilities"`
}
type RemoteProject struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Excludes []string `json:"excludes"`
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
