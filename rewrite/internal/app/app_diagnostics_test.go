package app

import (
	"archive/zip"
	"context"
	"io"
	"strings"
	"testing"
)

func TestExportDiagnosticsCreatesRedactedBundle(t *testing.T) {
	app := newTestApp(t)
	path, err := app.ExportDiagnostics(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	found := map[string]bool{}
	for _, file := range zr.File {
		found[file.Name] = true
		rc, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(rc)
		rc.Close()
		if file.Name == "settings.json" && strings.Contains(string(data), app.cfg.Code) {
			t.Fatal("diagnostic settings leaked the pairing code")
		}
	}
	for _, name := range []string{"system.txt", "settings.json"} {
		if !found[name] {
			t.Fatalf("diagnostic bundle is missing %s", name)
		}
	}
}

func TestExportDiagnosticsActionIsRegistered(t *testing.T) {
	app := newTestApp(t)
	if _, ok := app.actions()["export-diagnostics"]; !ok {
		t.Fatal("export-diagnostics action is missing from App.actions()")
	}
}
