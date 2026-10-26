package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestVSSScriptsEscapeInputs(t *testing.T) {
	create := vssCreateScript(`C:\`)
	if !strings.Contains(create, `Create('C:\','ClientAccessible')`) {
		t.Fatalf("volume was not embedded in create script: %s", create)
	}
	remove := vssDeleteScript(`{00000000-0000-0000-0000-000000000000}`)
	if !strings.Contains(remove, `{00000000-0000-0000-0000-000000000000}`) {
		t.Fatalf("snapshot id was not embedded in delete script: %s", remove)
	}
	if !strings.Contains(remove, `.Delete()`) || strings.Contains(remove, `$r`) || strings.Contains(remove, `ReturnValue`) {
		t.Fatalf("delete must call the void WMI object method without inspecting a return value: %s", remove)
	}
}

func TestVSSOperationSerializationHonorsContext(t *testing.T) {
	vssOperationSlot <- struct{}{}
	defer func() { <-vssOperationSlot }()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := acquireVSSOperation(ctx); err == nil {
		releaseVSSOperation()
		t.Fatal("acquired a busy VSS slot instead of honoring cancellation")
	}
}

func TestVSSFailureOutputIsActionable(t *testing.T) {
	cleaned := cleanVSSOutput("VSS create failed: 9\r\n所在位置 行:4")
	if cleaned != "VSS create failed: 9" {
		t.Fatalf("unexpected clean output: %q", cleaned)
	}
	wrapped := explainVSSFailure(errors.New("VSS 操作失败：" + cleaned))
	if !strings.Contains(wrapped.Error(), "VSS create failed: 9") || !strings.Contains(wrapped.Error(), "诊断") {
		t.Fatalf("failure was not explained: %v", wrapped)
	}
}

func TestVSSResultSideChannel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "result.json")
	script := vssCreateScriptResult(`C:\`, path)
	if !strings.Contains(script, "WriteAllText") || !strings.Contains(script, path) {
		t.Fatalf("result path was not embedded: %s", script)
	}
	if err := os.WriteFile(path, []byte(`{"id":"{ABC}","device":"\\\\?\\GLOBALROOT\\Device\\HarddiskVolumeShadowCopy1","volume":"C:\\"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if id := readVSSResultID(path); id != "{ABC}" {
		t.Fatalf("side-channel ID = %q", id)
	}
}

func TestVSSNetworkPathDetection(t *testing.T) {
	if !vssNetworkPath(`\\server\share\project`) {
		t.Fatal("UNC project path was not recognized")
	}
	if vssNetworkPath(t.TempDir()) {
		t.Fatal("local temporary directory was classified as a network share")
	}
	if _, err := CreateVSSSnapshot(`\\server\share\project`); err == nil || !VSSNetworkUnsupported(err) {
		t.Fatalf("network snapshot should be a typed fallback, got %v", err)
	}
	if !VSSNetworkUnsupported(errors.New("一致性快照暂不支持网络路径")) {
		t.Fatal("legacy peer network error was not recognized")
	}
	if VSSNetworkUnsupported(errors.New("管理员权限不足")) {
		t.Fatal("unrelated snapshot error was classified as a network fallback")
	}
}

func TestVSSSnapshotRequiresElevation(t *testing.T) {
	if VSSElevated() {
		t.Skip("test only covers the non-elevated error path")
	}
	if _, err := CreateVSSSnapshot(t.TempDir()); err == nil || !strings.Contains(err.Error(), "管理员") {
		t.Fatalf("non-admin snapshot should be rejected, got %v", err)
	}
	diagnostics, err := VSSDiagnostics(context.Background())
	if err != nil || !strings.Contains(diagnostics, "管理员") {
		t.Fatalf("non-admin diagnostics should explain the permission boundary: %q %v", diagnostics, err)
	}
	if _, err := VSSStorage(context.Background()); err == nil || !strings.Contains(err.Error(), "管理员") {
		t.Fatalf("non-admin storage query should be rejected, got %v", err)
	}
}
