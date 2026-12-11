package agentapi

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestControlEndpointLifecycle(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	open := func(data, name string) *Server {
		t.Helper()
		server, err := Listen(data, func(_ context.Context, _ *Session, _ string, _ json.RawMessage) (any, error) {
			return PeersOutput{Peers: []Peer{{ID: name}}}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(server.Close)
		return server
	}
	client := func(data string) *Client {
		c := NewClient(data)
		t.Cleanup(c.Close)
		return c
	}
	query := func(c *Client, want string) {
		t.Helper()
		var out PeersOutput
		if err := c.Call(ctx, ListPeers, PeersInput{}, &out); err != nil || len(out.Peers) != 1 || out.Peers[0].ID != want {
			t.Fatalf("peers = %+v, err = %v, want %s", out, err, want)
		}
	}
	checkCode := func(c *Client, want string) {
		t.Helper()
		var failure *Error
		err := c.Call(ctx, ListPeers, PeersInput{}, new(PeersOutput))
		if !errors.As(err, &failure) || failure.Code != want {
			t.Fatalf("error = %v, want %s", err, want)
		}
	}

	one, two := t.TempDir(), t.TempDir()
	first, second := client(one), client(two)
	checkCode(first, "DESKTOP_NOT_RUNNING")
	old := open(one, "first")
	open(two, "second")
	query(first, "first")
	query(second, "second")
	old.Close()
	if _, err := os.Stat(filepath.Join(one, controlFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("closed endpoint descriptor was not removed: %v", err)
	}
	open(one, "restarted")
	checkCode(first, "DESKTOP_RESTARTED")
	query(first, "restarted")
	query(second, "second")
}
