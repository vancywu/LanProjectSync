// Package campus integrates CampusConnect's portal scripts with the local Windows client.
package campus

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"lanprojectsync/internal/engine"
)

// Vendored from Ye9137/CampusConnect commit
// 7761c20eb63245da796cbbcf92b859dd74f1cf97 (2.1.9). PortalTemplate.js is
// Windows/source/PortalTemplate.js; PortalBootstrap.js is
// macOS/source/PortalBootstrap.js, which CampusConnect.csproj embeds as the
// shared bootstrap. Windows host logic is adapted from Core.cs, WifiService.cs,
// LocalStore.cs and PortalController.cs.
//
// Upstream relicensed on 2026-10-23: versions from 2.1.7 on are non-commercial,
// while the historical MIT grant for the code vendored at 2026-10-15 is
// preserved (LICENSE section five). This project is used non-commercially.
//
// Not ported: iframe-based portals (the host only submits in the top frame),
// local CAPTCHA OCR (13 MiB ONNX model), PPPoE/802.1X/client system
// authentication, login-agreement automation and per-school profiles. Wired
// web-portal mode is supported (see network_windows.go).
//
//go:embed upstream/*
var upstream embed.FS

type Profile struct {
	Enabled          bool   `json:"enabled"`
	Mode             string `json:"mode,omitempty"`
	SSID             string `json:"ssid"`
	URL              string `json:"url"`
	Username         string `json:"username"`
	Service          string `json:"service"`
	UserSelector     string `json:"user_selector"`
	PasswordSelector string `json:"password_selector"`
	SubmitSelector   string `json:"submit_selector"`
	AllowInsecure    bool   `json:"allow_insecure,omitempty"`
}
type stored struct {
	Profile
	Password string `json:"password"`
}
type Result struct {
	State   string `json:"state"`
	Message string `json:"message"`
	Checked int64  `json:"checked"`
}
type View struct {
	Profile
	HasPassword bool   `json:"has_password"`
	Result      Result `json:"result"`
	Schedule    string `json:"schedule"`
}
type Command struct {
	Op       string  `json:"op"`
	Profile  Profile `json:"profile"`
	Password string  `json:"password"`
}
type Manager struct {
	mu         sync.Mutex
	viewMu     sync.RWMutex
	view       View
	lastRead   time.Time
	data       string
	executable string
	configure  func(string, string, bool) error
}

func New(data string) *Manager {
	exe, _ := os.Executable()
	m := &Manager{data: data, executable: exe, configure: configureTask}
	p, e := load(data)
	m.cache(p, e)
	return m
}
func (m *Manager) cache(p stored, e error) {
	m.viewMu.Lock()
	defer m.viewMu.Unlock()
	m.view.Profile = p.Profile
	m.view.HasPassword = p.Password != ""
	m.view.Schedule = "每天 06:05"
	if e != nil {
		m.view.Result = Result{State: "error", Message: e.Error()}
	}
}
func defaults() stored {
	return stored{Profile: Profile{Mode: "wifi", SSID: "HNPI-STU", URL: "http://192.168.0.123"}}
}
func Origin(address string) string {
	u, e := url.Parse(address)
	if e != nil || u.User != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	host := strings.ToLower(u.Host)
	if (u.Scheme == "http" && u.Port() == "80") || (u.Scheme == "https" && u.Port() == "443") {
		host = strings.ToLower(u.Hostname())
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
	}
	return u.Scheme + "://" + host
}

// wired reports whether authentication runs over Ethernet. Profiles written
// before the mode field existed keep their old meaning: an empty Wi-Fi name was
// the documented way to select wired web authentication.
func (p Profile) wired() bool { return p.Mode == "wired" || (p.Mode == "" && p.SSID == "") }

func (p Profile) validate() error {
	if p.Mode != "" && p.Mode != "wifi" && p.Mode != "wired" {
		return errors.New("请选择 Wi-Fi 或有线网络")
	}
	if !p.wired() {
		if strings.TrimSpace(p.SSID) == "" {
			return errors.New("请填写校园 Wi-Fi 名称")
		}
		if len(p.SSID) > 32 || strings.ContainsAny(p.SSID, "\x00\r\n") {
			return errors.New("Wi-Fi 名称最多 32 字节")
		}
	}
	if Origin(p.URL) == "" || len(p.URL) > 8192 {
		return errors.New("请输入有效的 HTTP 或 HTTPS 认证地址")
	}
	if len(p.Username) > 512 || len(p.Service) > 512 || len(p.UserSelector) > 512 || len(p.PasswordSelector) > 512 || len(p.SubmitSelector) > 512 {
		return errors.New("配置内容过长")
	}
	return nil
}
func load(data string) (stored, error) {
	raw, e := os.ReadFile(filepath.Join(data, "network-auth.dat"))
	if os.IsNotExist(e) {
		return defaults(), nil
	}
	if e != nil {
		return stored{}, e
	}
	raw, e = unprotect(raw)
	if e != nil {
		return stored{}, errors.New("无法读取网络凭据，请使用原 Windows 用户或清除配置")
	}
	var p stored
	e = json.Unmarshal(raw, &p)
	if e == nil {
		e = p.Profile.validate()
	}
	return p, e
}
func save(data string, p stored) error {
	raw, e := json.Marshal(p)
	if e != nil {
		return e
	}
	raw, e = protect(raw)
	if e != nil {
		return e
	}
	if e = os.MkdirAll(data, 0700); e != nil {
		return e
	}
	f, e := os.CreateTemp(data, ".network-auth-*")
	if e != nil {
		return e
	}
	name := f.Name()
	defer os.Remove(name)
	_, e = f.Write(raw)
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	return replaceFile(name, filepath.Join(data, "network-auth.dat"))
}
func (m *Manager) View() View {
	m.viewMu.Lock()
	defer m.viewMu.Unlock()
	if time.Since(m.lastRead) > 5*time.Second {
		var r Result
		raw, e := os.ReadFile(filepath.Join(m.data, "network-status.json"))
		if e == nil && json.Unmarshal(raw, &r) == nil {
			m.view.Result = r
		}
		m.lastRead = time.Now()
	}
	return m.view
}
func (m *Manager) Start(ctx context.Context, changed func()) {
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		last := m.View().Result
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				r := m.View().Result
				if r != last {
					last = r
					changed()
				}
			}
		}
	}()
}
func (m *Manager) Reload() {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, e := load(m.data)
	m.viewMu.Lock()
	m.view.Result = Result{}
	m.lastRead = time.Time{}
	m.viewMu.Unlock()
	m.cache(p, e)
}
func (m *Manager) Action(c Command) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch c.Op {
	case "save":
		if e := c.Profile.validate(); e != nil {
			return e
		}
		old, e := load(m.data)
		if e != nil {
			return e
		}
		p := stored{Profile: c.Profile, Password: c.Password}
		if c.Password == "" && old.Password != "" && (p.Username != old.Username || Origin(p.URL) != Origin(old.URL)) {
			return errors.New("认证地址或账号已变化，请重新填写密码")
		}
		if c.Password == "" {
			p.Password = old.Password
		}
		if len(p.Password) > 4096 {
			return errors.New("密码过长")
		}
		if strings.HasPrefix(strings.ToLower(p.URL), "http://") && p.Password != "" && !p.AllowInsecure {
			return errors.New("HTTP 认证地址会明文传输密码，请改用 HTTPS，或勾选“允许不安全 HTTP”")
		}
		if p.Enabled && (p.Username == "" || p.Password == "") {
			return errors.New("请填写账号和密码")
		}
		if e = save(m.data, p); e != nil {
			return e
		}
		if e = m.configure(m.data, m.executable, p.Enabled); e != nil {
			_ = save(m.data, old)
			return e
		}
		m.cache(p, nil)
		return nil
	case "check", "open":
		p, e := load(m.data)
		if e != nil {
			return e
		}
		if e = p.Profile.validate(); e != nil {
			return e
		}
		return startCheck(m.executable, m.data, c.Op == "open")
	case "clear":
		if e := m.configure(m.data, m.executable, false); e != nil {
			return e
		}
		if e := os.Remove(filepath.Join(m.data, "network-auth.dat")); e != nil && !os.IsNotExist(e) {
			return e
		}
		_ = os.Remove(filepath.Join(m.data, "network-status.json"))
		m.cache(defaults(), nil)
		m.viewMu.Lock()
		m.view.Result = Result{}
		m.viewMu.Unlock()
		return nil
	}
	return errors.New("网络操作无效")
}
func (m *Manager) RemoveSchedule() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.configure(m.data, m.executable, false)
}

// RelocateScheduledTask updates the per-user Windows task from old data paths
// to the current path before migration removes the old directories.
func RelocateScheduledTask(legacyData []string, data, executable string) error {
	p, err := load(data)
	if err != nil {
		return err
	}
	if p.Enabled {
		if err := configureTask(data, executable, true); err != nil {
			return err
		}
	} else if err := configureTask(data, executable, false); err != nil {
		return err
	}
	for _, old := range legacyData {
		if strings.EqualFold(filepath.Clean(old), filepath.Clean(data)) {
			continue
		}
		if err := configureTask(old, executable, false); err != nil {
			return err
		}
	}
	return nil
}

func taskName(data string) string {
	s := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(data))))
	return "LanProjectSync-Network-" + hex.EncodeToString(s[:8])
}
func writeResult(data, state, message string) {
	_ = engine.AtomicJSON(filepath.Join(data, "network-status.json"), Result{State: state, Message: message, Checked: time.Now().Unix()})
}

// A successful ping can still be allowed before portal login. Verify known HTTP
// content instead; no redirects or explicit system proxy can masquerade as success.
func online(ctx context.Context) bool {
	checks := []struct {
		url, body string
		code      int
	}{{"http://www.msftconnecttest.com/connecttest.txt", "Microsoft Connect Test", 200}, {"https://www.gstatic.com/generate_204", "", 204}}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	results := make(chan bool, len(checks))
	for _, check := range checks {
		go func() {
			req, e := http.NewRequestWithContext(ctx, "GET", check.url, nil)
			if e != nil {
				results <- false
				return
			}
			client := &http.Client{Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Timeout: 5 * time.Second}
			defer client.CloseIdleConnections()
			resp, e := client.Do(req)
			if e != nil {
				results <- false
				return
			}
			defer resp.Body.Close()
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4097))
			results <- resp.StatusCode == check.code && strings.TrimSpace(string(raw)) == check.body
		}()
	}
	for range checks {
		select {
		case ok := <-results:
			if ok {
				return true
			}
		case <-ctx.Done():
			return false
		}
	}
	return false
}
func script(p stored, statusOnly bool) string {
	cfg := map[string]any{"origin": Origin(p.URL), "username": p.Username, "password": p.Password, "serviceOption": p.Service, "userSelector": p.UserSelector, "passwordSelector": p.PasswordSelector, "submitSelector": p.SubmitSelector, "submit": true, "confirmSubmit": true, "statusOnly": statusOnly}
	raw, _ := json.Marshal(cfg)
	js, _ := upstream.ReadFile("upstream/PortalTemplate.js")
	return strings.Replace(string(js), "/*CAMPUS_CONFIG*/", string(raw), 1)
}
func bootstrap(p Profile) string {
	raw, _ := json.Marshal(Origin(p.URL))
	js, _ := upstream.ReadFile("upstream/PortalBootstrap.js")
	return strings.Replace(string(js), "/*CAMPUS_ORIGIN*/", string(raw), 1)
}
func License() string { b, _ := upstream.ReadFile("upstream/LICENSE"); return string(b) }

// forceWifiReconnect reports whether this run should drop an existing
// association first. Only the daily task does it; manual checks stay gentle.
func forceWifiReconnect(mode string, p stored) bool {
	return mode == "scheduled" && !p.wired()
}

func Run(data, mode string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	manual := mode == "open"
	if data == "" {
		local := os.Getenv("LOCALAPPDATA")
		if local == "" {
			local, _ = os.UserHomeDir()
		}
		data = filepath.Join(local, "GeneralStore")
	}
	data, _ = filepath.Abs(data)
	unlock, e := lockRun(data)
	if e != nil {
		return e
	}
	defer unlock()
	p, e := load(data)
	if e != nil {
		writeResult(data, "error", e.Error())
		return e
	}
	if mode == "scheduled" && !p.Enabled {
		return nil
	}
	// The 06:05 task deliberately reassociates Wi-Fi and then always runs the
	// portal flow, even if the online probe already succeeds: the school network
	// usually logs in by itself after reconnecting, but the explicit portal pass
	// is what this project promises.
	scheduledWiFi := forceWifiReconnect(mode, p)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	writeResult(data, "checking", "正在检查网络")
	if !manual && !scheduledWiFi && online(ctx) {
		writeResult(data, "online", "网络已连通，无需认证")
		return nil
	}
	if e = ensureNetwork(ctx, p, scheduledWiFi); e != nil {
		writeResult(data, "error", e.Error())
		return e
	}
	if !manual && !scheduledWiFi && online(ctx) {
		writeResult(data, "online", "网络已连通，无需认证")
		return nil
	}
	writeResult(data, "authenticating", "正在认证校园网络")
	probe := online
	if scheduledWiFi {
		// Give the fresh association time to reach the login page and let the
		// portal fill run at least a few times before the online probe may end
		// the session. Windows often authenticates by itself right after the
		// reconnect; this keeps the promised explicit portal pass.
		started := time.Now()
		probe = func(ctx context.Context) bool {
			return time.Since(started) > 12*time.Second && online(ctx)
		}
	}
	e = portal(ctx, data, p, manual, probe)
	if e != nil {
		writeResult(data, "error", e.Error())
		return e
	}
	return nil
}
