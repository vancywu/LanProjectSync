//go:build darwin

package terminal

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDarwinVaultProtectRoundTripAndTamperRejection(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	plaintext := []byte(`{"sync:device:peer-1":"secret-value"}`)
	ciphertext, err := protect(plaintext)
	if err != nil {
		t.Fatalf("protect failed: %v", err)
	}
	if !bytes.HasPrefix(ciphertext, []byte(darwinVaultHeader)) {
		t.Fatalf("missing header prefix in protected payload")
	}
	got, err := unprotect(ciphertext)
	if err != nil {
		t.Fatalf("unprotect failed: %v", err)
	}
	if !bytes.Equal(got, plaintext) {
		t.Fatalf("round-trip mismatch: got %q want %q", got, plaintext)
	}

	tampered := append([]byte(nil), ciphertext...)
	tampered[len(tampered)-1] ^= 0xff
	if _, err := unprotect(tampered); err == nil {
		t.Fatal("expected tampered payload to fail decryption")
	}
}

func TestDarwinPTYConsoleSessionLifecycle(t *testing.T) {
	if !Supported() {
		t.Fatal("Darwin terminal must report Supported() == true")
	}
	dir := t.TempDir()
	for _, shell := range []string{"sh", "powershell"} {
		t.Run(shell, func(t *testing.T) {
			con, err := startConsole(shell, dir, 80, 24)
			if err != nil {
				t.Fatalf("startConsole(%q) failed: %v", shell, err)
			}
			defer func() { _ = con.Close() }()

			if err := con.Resize(100, 30); err != nil {
				t.Fatalf("Resize failed: %v", err)
			}
			if _, err := con.Write([]byte("echo DARWIN_PTY_OK\n")); err != nil {
				t.Fatalf("Write failed: %v", err)
			}

			outCh := make(chan string, 1)
			go func() {
				var buf bytes.Buffer
				tmp := make([]byte, 4096)
				deadline := time.Now().Add(4 * time.Second)
				for time.Now().Before(deadline) {
					n, readErr := con.Read(tmp)
					if n > 0 {
						buf.Write(tmp[:n])
						if strings.Contains(buf.String(), "DARWIN_PTY_OK") {
							outCh <- buf.String()
							return
						}
					}
					if readErr != nil {
						outCh <- buf.String()
						return
					}
				}
				outCh <- buf.String()
			}()

			select {
			case out := <-outCh:
				if !strings.Contains(out, "DARWIN_PTY_OK") {
					t.Fatalf("PTY output did not contain marker: %q", out)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for PTY output")
			}

			if err := con.Close(); err != nil && !strings.Contains(err.Error(), "file already closed") {
				t.Fatalf("Close failed: %v", err)
			}
			waitCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if _, err := con.Wait(waitCtx); err != nil {
				t.Fatalf("Wait failed after Close: %v", err)
			}
		})
	}
}

func TestDarwinTerminalManagerRemoteSessionEndToEnd(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m, err := New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	secret := Secret()
	req, err := m.Request(Command{Secret: secret, Name: "MacPeer", Device: "mac-peer"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Decide(req.ID, true); err != nil {
		t.Fatal(err)
	}

	cwd := t.TempDir()
	created, err := m.Remote(context.Background(), Command{Op: "create", Secret: secret, Shell: "zsh", Cols: 80, Rows: 24}, cwd)
	if err != nil {
		t.Fatalf("Remote create failed: %v", err)
	}
	if _, err := m.Remote(context.Background(), Command{Op: "input", ID: created.ID, Secret: secret, Data: []byte("pwd\n")}, cwd); err != nil {
		t.Fatalf("Remote input failed: %v", err)
	}

	found := false
	deadline := time.Now().Add(4 * time.Second)
	var offset int64
	var collected strings.Builder
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		reply, pollErr := m.Remote(ctx, Command{Op: "poll", ID: created.ID, Secret: secret, Offset: offset}, cwd)
		cancel()
		if pollErr != nil {
			t.Fatalf("Remote poll failed: %v", pollErr)
		}
		if len(reply.Data) > 0 {
			collected.Write(reply.Data)
			offset = reply.Offset
			if strings.Contains(collected.String(), filepath.Base(cwd)) || strings.Contains(collected.String(), cwd) {
				found = true
				break
			}
		}
	}
	if !found {
		t.Fatalf("expected pwd output in terminal session, got %q", collected.String())
	}
	if _, err := m.Remote(context.Background(), Command{Op: "end", ID: created.ID, Secret: secret}, cwd); err != nil {
		t.Fatalf("Remote end failed: %v", err)
	}
}
