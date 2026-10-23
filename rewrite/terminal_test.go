package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"lanprojectsync/internal/engine"
	"lanprojectsync/internal/terminal"
)

func TestTerminalAuthenticatedTwoAppFlowAndBrowserGuards(t *testing.T) {
	if !terminal.Supported() {
		t.Skip("ConPTY unsupported")
	}
	sender := newTestApp(t)
	receiver := newTestApp(t)
	sender.service.Mu.Lock()
	sender.cfg.Code = receiver.cfg.Code
	sender.service.Key = engine.Key(receiver.cfg.Code)
	sender.service.Mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if e := sender.connect(ctx, receiver.Address(), true, ""); e != nil {
		t.Fatal(e)
	}
	if _, e := sender.Terminal("", terminal.Command{Op: "create", Shell: "cmd", Cols: 80, Rows: 24}); e == nil {
		t.Fatal("terminal opened without approval")
	}
	request, e := sender.Terminal("", terminal.Command{Op: "request"})
	if e != nil || request.State != "waiting" {
		t.Fatalf("request: %+v %v", request, e)
	}
	pending := receiver.terminals.Local().Requests
	if len(pending) != 1 {
		t.Fatal("approval missing on receiver")
	}
	// Local-only decision; never a remotely callable operation.
	if e := receiver.terminals.Decide(request.ID, true); e != nil {
		t.Fatal(e)
	}
	permission, e := sender.Terminal("", terminal.Command{Op: "permission", ID: request.ID})
	if e != nil || permission.State != "approved" {
		t.Fatal("approval not visible on sender")
	}
	if _, e := sender.Terminal("", terminal.Command{Op: "create", Project: "missing-project", Shell: "cmd", Cols: 80, Rows: 24}); e == nil {
		t.Fatal("unknown project accepted")
	}
	created, e := sender.Terminal("", terminal.Command{Op: "create", Shell: "cmd", Cols: 80, Rows: 24})
	if e != nil {
		t.Fatal(e)
	}
	for _, text := range []string{"\x1b[1;1R", "echo LPS_AUTHENTICATED_TERMINAL\r"} {
		if _, e = sender.Terminal("", terminal.Command{Op: "input", ID: created.ID, Data: []byte(text)}); e != nil {
			t.Fatal(e)
		}
	}
	var output strings.Builder
	var offset int64
	for !strings.Contains(output.String(), "LPS_AUTHENTICATED_TERMINAL") {
		r, e := sender.Terminal("", terminal.Command{Op: "poll", ID: created.ID, Offset: offset})
		if e != nil {
			t.Fatal(e)
		}
		offset = r.Offset
		output.Write(r.Data)
		if strings.Contains(string(r.Data), "\x1b[6n") {
			sender.Terminal("", terminal.Command{Op: "input", ID: created.ID, Data: []byte("\x1b[1;1R")})
		}
		if ctx.Err() != nil {
			t.Fatal("terminal stream did not arrive")
		}
	}
	sender.mu.Lock()
	var tp *terminalPeer
	for _, peer := range sender.terminalPeers {
		tp = peer
		break
	}
	sender.mu.Unlock()
	if tp == nil || tp.client.CurrentTransferPaths() != nil {
		t.Fatal("terminal shares transfer retries")
	}
	control, e := NewControl(sender)
	if e != nil {
		t.Fatal(e)
	}
	defer control.Close()
	body, _ := json.Marshal(terminal.Command{Op: "list"})
	for _, test := range []struct {
		token, origin string
		want          int
	}{{"", control.origin, 403}, {control.token, "https://untrusted.example", 403}, {control.token, "", 403}, {control.token, control.origin, 200}} {
		req, _ := http.NewRequest("POST", control.origin+"/api/terminal", bytes.NewReader(body))
		req.Header.Set("X-LPS-Token", test.token)
		req.Header.Set("Origin", test.origin)
		req.Header.Set("Content-Type", "application/json")
		response, e := http.DefaultClient.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		io.Copy(io.Discard, response.Body)
		response.Body.Close()
		if response.StatusCode != test.want {
			t.Fatalf("browser guard: got %d want %d", response.StatusCode, test.want)
		}
	}
	grant := receiver.terminals.Local().Grants[0]
	if _, e = receiver.Terminal("", terminal.Command{Op: "revoke", ID: grant.ID}); e != nil {
		t.Fatal(e)
	}
	if _, e = sender.Terminal("", terminal.Command{Op: "list"}); e == nil {
		t.Fatal("revoked remote still accepted")
	}
}
