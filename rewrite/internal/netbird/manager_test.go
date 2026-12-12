//go:build !nonetbird

package netbird

import (
	"context"
	"net"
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

func TestStartRejectsInvalidPortOrServe(t *testing.T) {
	m := New(t.TempDir(), nil)
	if err := m.Start(context.Background(), "https://net.example.com", "dev", "", 0, func(net.Listener) error { return nil }); err == nil {
		t.Fatal("expected Start with port 0 to fail")
	}
	if err := m.Start(context.Background(), "https://net.example.com", "dev", "", 65536, func(net.Listener) error { return nil }); err == nil {
		t.Fatal("expected Start with port > 65535 to fail")
	}
	if err := m.Start(context.Background(), "https://net.example.com", "dev", "", 19000, nil); err == nil {
		t.Fatal("expected Start with nil serve callback to fail")
	}
}

func TestServeExitReleasesOnlyItsOwnListener(t *testing.T) {
	m := New(t.TempDir(), nil)
	serve := func(listener net.Listener) error { return nil }
	first, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = first.Close() })
	if err := m.serveListener(first, serve); err != nil {
		t.Fatal(err)
	}
	previous := m.listener
	second, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = second.Close() })
	if err := m.serveListener(second, serve); err != nil {
		t.Fatal(err)
	}
	current := m.listener
	if err := previous.Close(); err != nil {
		t.Fatal(err)
	}
	if m.listener != current {
		t.Fatal("exit of the old accept loop cleared the new listener")
	}
	if err := current.Close(); err != nil {
		t.Fatal(err)
	}
	if m.listener != nil {
		t.Fatal("closed listener still blocks restoration")
	}
}
