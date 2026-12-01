package papilot

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPanelAssetsServesTheWorkspaceAndItsAPI(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		switch r.URL.Path {
		case "/":
			_, _ = io.WriteString(w, "workspace")
		case "/api/projects/open":
			body, err := io.ReadAll(r.Body)
			if err != nil || r.Header.Get("Origin") != "http://"+r.Host ||
				r.Header.Get("X-Papilot-Token") != "workspace-token" || string(body) != `{"path":"paper"}` {
				t.Errorf("unexpected Papilot request: origin=%q body=%q error=%v", r.Header.Get("Origin"), body, err)
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()
	m := NewManager(t.TempDir())
	m.state.Running, m.state.URL = true, backend.URL
	panel := m.PanelAssets()

	page := httptest.NewRecorder()
	panel.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "http://wails.localhost/papilot/", nil))
	if page.Code != http.StatusOK || page.Body.String() != "workspace" || page.Header().Get("X-Frame-Options") != "SAMEORIGIN" {
		t.Fatalf("unexpected workspace response: %d, %q, %v", page.Code, page.Body.String(), page.Header())
	}

	request := httptest.NewRequest(http.MethodPost, "http://wails.localhost/api/projects/open", strings.NewReader(`{"path":"paper"}`))
	request.Header.Set("Origin", "http://wails.localhost")
	request.Header.Set("X-Papilot-Token", "workspace-token")
	result := httptest.NewRecorder()
	panel.ServeHTTP(result, request)
	if result.Code != http.StatusNoContent {
		t.Fatalf("unexpected workspace API response: %d", result.Code)
	}
}

func TestUninstallKeepsDataAndClearsVersion(t *testing.T) {
	root := t.TempDir()
	m := NewManager(root)
	m.current = initialVersion
	if err := m.saveStateLocked(); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(m.dataDir, "papers", "imported", "main.tex")
	writeTestFile(t, project, "paper")
	if err := m.Uninstall(false); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	done := m.opDone
	m.mu.Unlock()
	<-done
	if status := NewManager(root).Status(); status.Error != "" || status.Version != "" || status.Installed {
		t.Fatalf("unexpected status after uninstall and restart: %+v", status)
	}
	if _, err := os.Stat(filepath.Join(root, "state.json")); !os.IsNotExist(err) {
		t.Fatalf("uninstall kept the version file: %v", err)
	}
	readTestFile(t, project, "paper")
}

func TestActivationKeepsBackupWhenDatabaseRestoreFails(t *testing.T) {
	m := NewManager(t.TempDir())
	m.current = initialVersion
	database := filepath.Join(m.dataDir, "papilot.sqlite")
	writeTestFile(t, database, "old database")
	writeTestFile(t, filepath.Join(m.dataDir, "papilot.sqlite-shm", "occupied"), "occupied")
	stage := filepath.Join(m.versions, ".install-test")
	if err := os.MkdirAll(stage, 0700); err != nil {
		t.Fatal(err)
	}
	err := m.activateStage(context.Background(), "0.15.1", stage, "updating")
	if err == nil || !strings.Contains(err.Error(), "恢复 Papilot 数据失败") {
		t.Fatalf("expected an explicit restore failure, got %v", err)
	}
	backups, err := filepath.Glob(filepath.Join(m.root, "rollback", "database-*", "papilot.sqlite"))
	if err != nil || len(backups) != 1 {
		t.Fatalf("expected a retained pre-update backup, got %v, %v", backups, err)
	}
	readTestFile(t, backups[0], "old database")
}

func writeTestFile(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

func readTestFile(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != want {
		t.Fatalf("unexpected %s contents: %q, %v", path, data, err)
	}
}
