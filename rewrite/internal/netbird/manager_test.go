package netbird

import (
	"strings"
	"testing"
)

func TestNormalizeManagementURL(t *testing.T) {
	got, err := normalizeManagementURL("  https://net.example.com/  ")
	if err != nil || got != "https://net.example.com" {
		t.Fatalf("got %q err=%v", got, err)
	}
	for _, bad := range []string{"http://net.example.com", "https://user:pass@net.example.com", "https://", ""} {
		if _, err := normalizeManagementURL(bad); err == nil {
			t.Errorf("input %q should be rejected", bad)
		}
	}
}

func TestDefaultDeviceName(t *testing.T) {
	name := defaultDeviceName()
	if !strings.HasPrefix(name, "GeneralStore") {
		t.Fatalf("unexpected device name %q", name)
	}
}
