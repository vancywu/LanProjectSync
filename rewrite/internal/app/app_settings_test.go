package app

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"

	"lanprojectsync/internal/engine"
)

func TestUnavailableSettingsPortRestoresService(t *testing.T) {
	a := newTestApp(t)
	old := a.cfg
	occupied, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer occupied.Close()
	port := occupied.Addr().(*net.TCPAddr).Port
	e = a.manage(context.Background(), Command{Action: "settings", Name: "Changed", Code: engine.ID(), Parallel: 8, Port: port})
	if e == nil {
		t.Fatal("occupied port accepted")
	}
	if a.cfg.Name != old.Name || a.cfg.Code != old.Code || a.cfg.Port != old.Port {
		t.Fatal("settings were lost")
	}
	c := engine.NewClient(testAddress(a), old.Code)
	defer c.Close()
	info, e := c.Connect(context.Background(), nil)
	if e != nil {
		t.Fatal(e)
	}
	if !info.Capabilities["host_metrics"] {
		t.Fatal("restored service lost host metrics")
	}
}

func TestResetPreservesExplicitPortAndProjectFiles(t *testing.T) {
	a := newTestApp(t)
	port := a.service.Port()
	root := filepath.Join(filepath.Dir(a.data), "project")
	os.MkdirAll(root, 0700)
	os.WriteFile(filepath.Join(root, "untouched"), []byte("keep"), 0600)
	a.cfg.Projects["p"] = engine.Project{Name: "P", Path: root}
	a.save()
	if e := a.manage(context.Background(), Command{Action: "reset-data"}); e != nil {
		t.Fatal(e)
	}
	if a.service.Port() != port || len(a.cfg.Projects) != 0 {
		t.Fatal("reset state incorrect")
	}
	body, _ := os.ReadFile(filepath.Join(root, "untouched"))
	if string(body) != "keep" {
		t.Fatal("project changed")
	}
	c := engine.NewClient(testAddress(a), a.cfg.Code)
	defer c.Close()
	info, e := c.Connect(t.Context(), nil)
	if e != nil || !info.Capabilities["host_metrics"] {
		t.Fatalf("reset service metrics capability = %t, err = %v", info.Capabilities["host_metrics"], e)
	}
}

func TestDataDirectoryNeverCanBeProjectOrSendRoot(t *testing.T) {
	a := newTestApp(t)
	for _, root := range []string{a.data, filepath.Dir(a.data), filepath.Join(a.data, "staging")} {
		if !a.overlapsData(root) {
			t.Fatalf("unsafe root: %s", root)
		}
	}
	if a.overlapsData(filepath.Join(filepath.Dir(a.data), "project")) {
		t.Fatal("unrelated sibling rejected")
	}
}

func TestBackupSettingIsExposedAndSaved(t *testing.T) {
	app := newTestApp(t)
	if app.State()["backup_enabled"] != false {
		t.Fatal("fresh UI must show disabled backups")
	}
	for _, enabled := range []bool{true, false} {
		cmd := Command{Action: "settings", Name: app.cfg.Name, Code: app.cfg.Code, Parallel: app.cfg.Parallel, Port: app.cfg.Port, FullCheck: app.cfg.FullCheck, BackupEnabled: enabled}
		if err := app.manage(context.Background(), cmd); err != nil {
			t.Fatal(err)
		}
		cfg, err := engine.LoadConfig(app.data, "")
		if err != nil {
			t.Fatal(err)
		}
		if cfg.BackupEnabled != enabled || app.State()["backup_enabled"] != enabled {
			t.Fatal("backup toggle not persisted or exposed")
		}
	}
}
