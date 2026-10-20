package engine

import (
	"strings"
	"testing"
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
	if !strings.Contains(remove, `if($r -ne 0)`) || strings.Contains(remove, `$r.ReturnValue`) {
		t.Fatalf("delete return value must be treated as a scalar uint32: %s", remove)
	}
}

func TestVSSSnapshotRequiresElevation(t *testing.T) {
	if VSSElevated() {
		t.Skip("test only covers the non-elevated error path")
	}
	if _, err := CreateVSSSnapshot(t.TempDir()); err == nil || !strings.Contains(err.Error(), "管理员") {
		t.Fatalf("non-admin snapshot should be rejected, got %v", err)
	}
}
