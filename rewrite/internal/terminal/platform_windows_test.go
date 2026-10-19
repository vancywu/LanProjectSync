//go:build windows

package terminal

import (
	"context"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"golang.org/x/sys/windows"
)

func TestVaultDPAPIRoundTrip(t *testing.T) {
	data := t.TempDir()
	v, e := OpenVault(data)
	if e != nil {
		t.Fatal(e)
	}
	secret, e := v.Get("server-fingerprint")
	if e != nil {
		t.Fatal(e)
	}
	raw, e := os.ReadFile(v.path)
	if e != nil {
		t.Fatal(e)
	}
	if strings.Contains(string(raw), secret) {
		t.Fatal("plaintext credential stored")
	}
	reopened, e := OpenVault(data)
	if e != nil {
		t.Fatal(e)
	}
	again, e := reopened.Get("server-fingerprint")
	if e != nil || again != secret {
		t.Fatal("credential changed")
	}
}

func TestRealConPTYEndTerminatesChildProcess(t *testing.T) {
	if !Supported() {
		t.Skip("ConPTY unsupported")
	}
	m, secret, _ := managerFixture(t)
	m.start = startConsole
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	r, e := m.Remote(ctx, Command{Op: "create", Secret: secret, Shell: "powershell", Cols: 100, Rows: 30}, t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	id := r.ID
	send := func(text string) {
		t.Helper()
		if _, e := m.Remote(ctx, Command{Op: "input", ID: id, Secret: secret, Data: []byte(text)}, ""); e != nil {
			t.Fatal(e)
		}
	}
	// UseShellExecute=false keeps the spawned process in the inherited job.
	command := `$p=New-Object System.Diagnostics.Process; $p.StartInfo.FileName="$env:SystemRoot\System32\cmd.exe"; $p.StartInfo.Arguments='/c ping -t 127.0.0.1'; $p.StartInfo.UseShellExecute=$false; $p.StartInfo.CreateNoWindow=$true; [void]$p.Start(); Write-Output ('CHILD_PID='+$p.Id)`
	var output strings.Builder
	var offset int64
	answered := 0
	read := func() {
		t.Helper()
		r, e = m.Remote(ctx, Command{Op: "poll", ID: id, Secret: secret, Offset: offset}, "")
		if e != nil {
			t.Fatalf("read: %v; output: %q", e, ansi.Strip(output.String()))
		}
		offset = r.Offset
		output.Write(r.Data)
		queries := strings.Count(output.String(), "\x1b[6n")
		for answered < queries {
			send("\x1b[1;1R")
			answered++
		}
	}
	for !strings.Contains(ansi.Strip(output.String()), "PS ") {
		read()
	}
	send(command + "\r")
	pattern := regexp.MustCompile(`CHILD_PID=(\d+)`)
	var match []string
	for match == nil {
		read()
		match = pattern.FindStringSubmatch(ansi.Strip(output.String()))
	}
	pid, _ := strconv.ParseUint(match[1], 10, 32)
	handle, e := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if e != nil {
		t.Fatal(e)
	}
	defer windows.CloseHandle(handle)
	var code uint32
	if e = windows.GetExitCodeProcess(handle, &code); e != nil || code != 259 {
		t.Fatalf("child not running: %d %v", code, e)
	}
	if _, e = m.Remote(ctx, Command{Op: "end", ID: id, Secret: secret}, ""); e != nil {
		t.Fatal(e)
	}
	status, e := windows.WaitForSingleObject(handle, 3000)
	if e != nil || status != windows.WAIT_OBJECT_0 {
		t.Fatalf("child survived end: %d %v", status, e)
	}
}
func TestRealConPTYInteractiveDetachResizeAndEnd(t *testing.T) {
	if !Supported() {
		t.Skip("ConPTY unsupported")
	}
	m, secret, _ := managerFixture(t)
	m.start = startConsole
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	r, e := m.Remote(ctx, Command{Op: "create", Secret: secret, Shell: "cmd", Cols: 80, Rows: 24}, t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	id := r.ID
	send := func(text string) {
		t.Helper()
		if _, e := m.Remote(ctx, Command{Op: "input", ID: id, Secret: secret, Data: []byte(text)}, ""); e != nil {
			t.Fatal(e)
		}
	}
	// ConPTY asks the terminal for the cursor position during initialization.
	send("\x1b[1;1R")
	send("echo LPS_REAL_TERMINAL\r")
	var offset int64
	var text strings.Builder
	for !strings.Contains(text.String(), "LPS_REAL_TERMINAL") {
		r, e = m.Remote(ctx, Command{Op: "poll", ID: id, Secret: secret, Offset: offset}, "")
		if e != nil {
			t.Fatal(e)
		}
		offset = r.Offset
		text.Write(r.Data)
		if strings.Contains(string(r.Data), "\x1b[6n") {
			send("\x1b[1;1R")
		}
	}
	if _, e = m.Remote(ctx, Command{Op: "resize", ID: id, Secret: secret, Cols: 100, Rows: 30}, ""); e != nil {
		t.Fatal(e)
	}
	// Cancel a consumer, then use a fresh one: the process and its working directory survive.
	detached, stop := context.WithCancel(context.Background())
	stop()
	m.Remote(detached, Command{Op: "poll", ID: id, Secret: secret, Offset: offset}, "")
	send("echo LPS_AFTER_DETACH\r")
	text.Reset()
	for !strings.Contains(text.String(), "LPS_AFTER_DETACH") {
		r, e = m.Remote(ctx, Command{Op: "poll", ID: id, Secret: secret, Offset: offset}, "")
		if e != nil {
			t.Fatal(e)
		}
		offset = r.Offset
		text.Write(r.Data)
		if strings.Contains(string(r.Data), "\x1b[6n") {
			send("\x1b[1;1R")
		}
	}
	r, e = m.Remote(ctx, Command{Op: "poll", ID: id, Secret: secret, Snapshot: true}, "")
	if e != nil || !r.Reset || r.Cols != 100 {
		t.Fatalf("snapshot: %+v %v", r, e)
	}
	if _, e = m.Remote(ctx, Command{Op: "end", ID: id, Secret: secret}, ""); e != nil {
		t.Fatal(e)
	}
}
