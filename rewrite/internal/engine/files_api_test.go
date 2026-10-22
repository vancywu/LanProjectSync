package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileWritesRequireExplicitSharePermission(t *testing.T) {
	_, remote, _, service, client := fixture(t)
	var reply map[string]any
	if err := client.Call(context.Background(), "POST", "/fs/op", map[string]string{
		"project": "project", "op": "mkdir", "path": "blocked",
	}, &reply, ""); err == nil || !strings.Contains(err.Error(), "未开启") {
		t.Fatalf("write without permission was not rejected: %v", err)
	}
	service.Mu.Lock()
	project := service.Config.Projects["project"]
	project.FileWrite = true
	service.Config.Projects["project"] = project
	service.Mu.Unlock()
	if err := client.Call(context.Background(), "POST", "/fs/op", map[string]string{
		"project": "project", "op": "mkdir", "path": "created",
	}, &reply, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(remote, "created")); err != nil {
		t.Fatal(err)
	}
	if err := client.Call(context.Background(), "POST", "/fs/op", map[string]string{
		"project": "project", "op": "rename", "path": "created", "name": "renamed",
	}, &reply, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(remote, "renamed")); err != nil {
		t.Fatal(err)
	}
	if err := client.Call(context.Background(), "POST", "/fs/op", map[string]string{
		"project": "project", "op": "delete", "path": "renamed",
	}, &reply, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(remote, "renamed")); !os.IsNotExist(err) {
		t.Fatalf("remote delete did not remove directory: %v", err)
	}
}

func TestFileUploadDownloadRoundTrip(t *testing.T) {
	_, remote, _, service, client := fixture(t)
	service.Mu.Lock()
	project := service.Config.Projects["project"]
	project.FileWrite = true
	service.Config.Projects["project"] = project
	service.Mu.Unlock()
	local := filepath.Join(t.TempDir(), "source.txt")
	if err := os.WriteFile(local, []byte("file panel transfer"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := client.UploadFS(context.Background(), "project", "uploaded.txt", local, false); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(remote, "uploaded.txt"))
	if err != nil || string(raw) != "file panel transfer" {
		t.Fatalf("upload content mismatch: %q %v", raw, err)
	}
	if _, err := client.UploadFS(context.Background(), "project", "uploaded.txt", local, false); err == nil {
		t.Fatal("upload overwrite without flag was accepted")
	}
	downloaded := filepath.Join(t.TempDir(), "downloaded.txt")
	if _, err := client.DownloadFS(context.Background(), "project", "uploaded.txt", downloaded, false); err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile(downloaded)
	if err != nil || string(raw) != "file panel transfer" {
		t.Fatalf("download content mismatch: %q %v", raw, err)
	}
}
