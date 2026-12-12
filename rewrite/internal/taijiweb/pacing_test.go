package taijiweb

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRelayCooldownStopsNewSessionsAndDoesNotReplayCompletion(t *testing.T) {
	var sessions, completions atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/chat/session":
			sessions.Add(1)
			fmt.Fprint(w, `{"code":0,"data":{"id":1}}`)
		case "/chat/completions":
			completions.Add(1)
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(http.StatusTooManyRequests)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	client := &Client{http: upstream.Client(), base: upstream.URL}
	gateway := Gateway(client, "model", "key")
	for range 2 {
		r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(
			`{"model":"taiji-web-text","messages":[{"role":"user","content":"test"}]}`))
		r.Header.Set("Authorization", "Bearer key")
		w := httptest.NewRecorder()
		gateway.ServeHTTP(w, r)
		if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "60" {
			t.Fatalf("upstream cooldown lost: %d %s %s", w.Code, w.Header(), w.Body)
		}
	}
	if sessions.Load() != 1 || completions.Load() != 1 {
		t.Fatalf("upstream requests continued after throttling: %d sessions, %d completions", sessions.Load(), completions.Load())
	}
}

func TestCompletionPacingRejectsOverlapAndCancelsWait(t *testing.T) {
	var pacing completionPacing
	if err := pacing.begin(t.Context()); err != nil {
		t.Fatal(err)
	}
	var busy *relayWait
	if err := pacing.begin(t.Context()); !errors.As(err, &busy) {
		t.Fatalf("overlapping completion was admitted: %v", err)
	}
	pacing.finish(true)
	if remaining := time.Until(pacing.next); remaining > minCompletionGap+completionJitter || remaining < time.Second {
		t.Fatalf("unexpected completion interval: %v", remaining)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if err := pacing.begin(ctx); !errors.Is(err, context.DeadlineExceeded) || pacing.active {
		t.Fatalf("cancelled wait did not release completion slot: %v", err)
	}
}

func TestRetryAfterAcceptsHTTPDates(t *testing.T) {
	now := time.Date(2026, time.December, 13, 1, 0, 0, 0, time.UTC)
	if wait, ok := retryAfter(now.Add(30*time.Second).Format(http.TimeFormat), now); !ok || wait != 30*time.Second {
		t.Fatalf("incorrect Retry-After delay: %s, %v", wait, ok)
	}
}

func TestReadStreamDoesNotDuplicateSnapshotsAndDeltas(t *testing.T) {
	body := strings.NewReader("data: {\"code\":0,\"data\":{\"aiText\":\"甲\"}}\n\n" +
		"data: {\"code\":0,\"data\":\"甲\"}\n\n" +
		"data: {\"code\":0,\"data\":{\"aiText\":\"甲乙\"}}\n\n" +
		"data: [DONE]\n\n")
	var answer strings.Builder
	if err := readStream(body, func(text string) error {
		answer.WriteString(text)
		return nil
	}); err != nil || answer.String() != "甲乙" {
		t.Fatalf("unexpected answer %q: %v", answer.String(), err)
	}
}
