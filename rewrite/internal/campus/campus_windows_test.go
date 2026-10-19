//go:build windows

package campus

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/go-ole/go-ole"
)

// Real WebView2 and portal checks need an interactive Windows desktop and
// network access. Keep them opt-in so the default test suite stays headless.
func requireIntegration(t *testing.T) {
	t.Helper()
	if os.Getenv("LPS_INTEGRATION") != "1" {
		t.Skip("set LPS_INTEGRATION=1 to run the real WebView2 portal integration test")
	}
}

func TestOriginAndProfileRestrictions(t *testing.T) {
	for input, want := range map[string]string{"http://192.168.0.123/portal?token=x": "http://192.168.0.123", "HTTPS://Campus.Example:443/a": "https://campus.example", "http://[::1]:80": "http://[::1]", "https://campus.example:8443/a": "https://campus.example:8443", "file:///C:/x": "", "javascript:alert(1)": "", "http://user:secret@campus.example": "", "https:///x": ""} {
		if got := Origin(input); got != want {
			t.Errorf("origin %q: %q", input, got)
		}
	}
	p := defaults().Profile
	p.SSID = strings.Repeat("中", 11)
	if p.validate() == nil {
		t.Fatal("oversized SSID accepted")
	}
}
func TestDPAPIStorageAndPublicViewNeverExposePassword(t *testing.T) {
	data := t.TempDir()
	m := New(data)
	calls := 0
	m.configure = func(string, string, bool) error { calls++; return nil }
	p := defaults().Profile
	p.Username = "campus-user"
	p.Enabled = true
	const secret = "SENSITIVE_TEST_PASSWORD_123"
	if e := m.Action(Command{Op: "save", Profile: p, Password: secret}); e != nil {
		t.Fatal(e)
	}
	raw, e := os.ReadFile(filepath.Join(data, "network-auth.dat"))
	if e != nil {
		t.Fatal(e)
	}
	if strings.Contains(string(raw), secret) || strings.Contains(string(raw), p.Username) {
		t.Fatal("plaintext credentials on disk")
	}
	got, e := load(data)
	if e != nil || got.Password != secret {
		t.Fatal("password did not round trip", e)
	}
	view, _ := json.Marshal(m.View())
	if strings.Contains(string(view), secret) || !m.View().HasPassword {
		t.Fatal("public view leaks or loses password")
	}
	if e = m.Action(Command{Op: "save", Profile: p}); e != nil {
		t.Fatal(e)
	}
	got, _ = load(data)
	if got.Password != secret {
		t.Fatal("blank password did not retain saved value")
	}
	p.Username = "another-user"
	if e = m.Action(Command{Op: "save", Profile: p}); e == nil {
		t.Fatal("old password reused for new identity")
	}
	if e = m.Action(Command{Op: "clear"}); e != nil {
		t.Fatal(e)
	}
	if m.View().HasPassword || m.View().Enabled {
		t.Fatal("clear left credentials or schedule enabled")
	}
	if calls != 3 {
		t.Fatalf("unexpected schedule operations %d", calls)
	}
}
func TestScheduleFailureRollsBackSavedCredentials(t *testing.T) {
	m := New(t.TempDir())
	m.configure = func(string, string, bool) error { return errors.New("test registration failure") }
	p := defaults().Profile
	p.Enabled = true
	p.Username = "user"
	if m.Action(Command{Op: "save", Profile: p, Password: "secret"}) == nil {
		t.Fatal("registration error ignored")
	}
	got, e := load(m.data)
	if e != nil || got.Enabled || got.Password != "" {
		t.Fatal("failed save left automatic authentication enabled", e)
	}
}
func TestTaskXMLIsDaily0605LimitedAndUsesNoPassword(t *testing.T) {
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	for _, test := range []struct {
		hour int
		date string
	}{{5, "2026-10-15T06:05:00"}, {14, "2026-10-16T06:05:00"}} {
		raw := taskXML(`C:\工具 & 软件\LanProjectSync.exe`, `C:\用户\数据 & 配置`, "S-1-5-21-test", time.Date(2026, 10, 15, test.hour, 0, 0, 0, loc))
		if !strings.Contains(raw, test.date) || !strings.Contains(raw, "<DaysInterval>1</DaysInterval>") || !strings.Contains(raw, "<LogonType>InteractiveToken</LogonType>") || !strings.Contains(raw, "<RunLevel>LeastPrivilege</RunLevel>") || !strings.Contains(raw, "<StartWhenAvailable>true</StartWhenAvailable>") {
			t.Fatal("invalid scheduling policy")
		}
		raw = strings.Replace(raw, `encoding="UTF-16"`, `encoding="UTF-8"`, 1)
		var task struct {
			Actions struct {
				Exec struct {
					Command   string
					Arguments string
				}
			}
		}
		if e := xml.Unmarshal([]byte(raw), &task); e != nil {
			t.Fatal(e)
		}
		if task.Actions.Exec.Command != `C:\工具 & 软件\LanProjectSync.exe` || !strings.Contains(task.Actions.Exec.Arguments, `--network-check --data "C:\用户\数据 & 配置"`) {
			t.Fatal("task arguments incorrectly escaped")
		}
	}
}
func TestNativeWLANLayoutsMatchWindowsABI(t *testing.T) {
	if unsafe.Sizeof(wifiInterface{}) != 532 || unsafe.Sizeof(wifiConnection{}) != 604 || unsafe.Sizeof(availableNetwork{}) != 628 {
		t.Fatal("native WLAN structure layout mismatch")
	}
}
func TestWindowsTaskRegistrationRoundTrip(t *testing.T) {
	if os.Getenv("LPS_TEST_TASK_REGISTRATION") != "1" {
		t.Skip("isolated Windows scheduler integration check")
	}
	data := t.TempDir()
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		if e := configureTask(data, exe, false); e != nil {
			t.Error(e)
		}
	})
	if e = configureTask(data, exe, true); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	raw, e := systemCommand(ctx, "schtasks.exe", "/Query", "/TN", taskName(data), "/XML").CombinedOutput()
	if e != nil || len(raw) == 0 {
		t.Fatal("created task cannot be queried", e)
	}
	if e = configureTask(data, exe, false); e != nil {
		t.Fatal(e)
	}
	if systemCommand(ctx, "schtasks.exe", "/Query", "/TN", taskName(data)).Run() == nil {
		t.Fatal("test task not removed")
	}
}

func TestSTAInitializationCanBeRepeated(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := initializeSTA(); err != nil {
		t.Fatal(err)
	}
	defer ole.CoUninitialize()
	if err := initializeSTA(); err != nil {
		t.Fatal("S_FALSE must be accepted", err)
	}
	defer ole.CoUninitialize()
	if err := ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED); err == nil {
		ole.CoUninitialize()
		t.Fatal("incompatible apartment incorrectly succeeded")
	}
}
func TestPackagedPortalMainThreadStartup(t *testing.T) {
	exe := os.Getenv("LPS_CAMPUS_TEST_EXE")
	if exe == "" {
		t.Skip("requires packaged EXE")
	}
	seen := make(chan struct{})
	var once sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(seen) })
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html><body>Local portal startup test</body></html>"))
	}))
	defer server.Close()
	data := t.TempDir()
	p := defaults()
	p.SSID = ""
	p.URL = server.URL
	if err := save(data, p); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "--network-portal", "--data", data)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-seen:
		cancel()
		<-done
	case err := <-done:
		t.Fatalf("EXE exited before opening local portal: %v; %s", err, stderr.String())
	case <-ctx.Done():
		<-done
		t.Fatal("EXE did not open local portal before timeout")
	}
}
func TestRealWebViewPortalUsesUpstreamScriptAndVerifiesInternet(t *testing.T) {
	requireIntegration(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// Match the packaged EXE: WebView2's init has already initialized STA.
	if err := initializeSTA(); err != nil {
		t.Fatal(err)
	}
	defer ole.CoUninitialize()
	var accepted atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><body><form><input id="user" name="username"><input id="pass" type="password"><button type="button" onclick="fetch('/login',{method:'POST',body:new URLSearchParams({user:document.querySelector('#user').value,pass:document.querySelector('#pass').value})})">登录</button></form></body></html>`))
	})
	mux.HandleFunc("/login", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("user") == "fixture-user" && r.Form.Get("pass") == "fixture-password" {
			accepted.Store(true)
		}
		w.WriteHeader(204)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	p := defaults()
	p.SSID = ""
	p.URL = server.URL
	p.Username = "fixture-user"
	p.Password = "fixture-password"
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	data := t.TempDir()
	if e := portalWithProbe(ctx, data, p, false, func(context.Context) bool { return accepted.Load() }, func(string) bool { return true }); e != nil {
		t.Fatal(e)
	}
	if !accepted.Load() {
		t.Fatal("browser did not submit expected form credentials")
	}
	raw, _ := os.ReadFile(filepath.Join(data, "network-status.json"))
	var result Result
	_ = json.Unmarshal(raw, &result)
	if result.State != "online" {
		t.Fatalf("actual internet result not reflected: %s", result.State)
	}
}
