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
