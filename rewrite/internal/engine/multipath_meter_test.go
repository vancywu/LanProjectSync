package engine

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestMeterCountsUploadAndDownloadBytes(t *testing.T) {
	meter := newPathMeter()
	transport := &meteredTransport{base: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		if r.Body != nil {
			io.Copy(io.Discard, r.Body)
		}
		return &http.Response{
			StatusCode: 200,
			Body:       io.NopCloser(strings.NewReader(strings.Repeat("x", 4096))),
		}, nil
	}), meter: meter}

	request, err := http.NewRequest(http.MethodPost, "https://example.invalid/upload", strings.NewReader(strings.Repeat("y", 1024)))
	if err != nil {
		t.Fatal(err)
	}
	response, err := transport.RoundTrip(request)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, response.Body); err != nil {
		t.Fatal(err)
	}
	window := meter.drain(time.Now())
	if window.up != 1024 || window.down != 4096 {
		t.Fatalf("meter lost bytes: up=%d down=%d", window.up, window.down)
	}
	if window.requests != 1 {
		t.Fatalf("meter lost request count: %d", window.requests)
	}
}

func TestMeterWindowValidity(t *testing.T) {
	for _, tc := range []struct {
		name   string
		window meterWindow
		valid  bool
	}{
		{"idle", meterWindow{elapsed: time.Second}, false},
		{"download", meterWindow{down: 1 << 20, elapsed: time.Second, requests: 1, ttfb: 50 * time.Millisecond}, true},
		{"peer-stalled-download", meterWindow{down: 1 << 20, elapsed: time.Second, requests: 1, ttfb: 900 * time.Millisecond}, false},
		{"upload-after-commit", meterWindow{up: 8 << 20, down: 64, elapsed: time.Second, requests: 1, ttfb: 900 * time.Millisecond}, true},
		{"no-time", meterWindow{down: 1024}, false},
	} {
		if got := tc.window.validForRate(); got != tc.valid {
			t.Fatalf("%s: validForRate=%v", tc.name, got)
		}
	}
}

func TestSamplePathsPublishesSmoothedRate(t *testing.T) {
	pool := &TransferPaths{closed: false}
	path := &transferPath{meter: newPathMeter(), capacity: 10 << 20}
	pool.paths = []*transferPath{path}
	now := time.Now()
	path.meter.windowAt = now.Add(-time.Second)
	path.meter.down.Add(2 << 20)
	pool.samplePaths(now)
	if path.samples != 1 || path.bytesPerSecond != float64(2<<20) {
		t.Fatalf("first sample not published: %+v", path)
	}
	path.meter.windowAt = now.Add(-time.Second)
	path.meter.down.Add(4 << 20)
	pool.samplePaths(now)
	want := .8*float64(2<<20) + .2*float64(4<<20)
	if path.bytesPerSecond != want {
		t.Fatalf("EWMA did not smooth the second sample: got %v want %v", path.bytesPerSecond, want)
	}
}

func TestSamplePathsRejectsStalledWindows(t *testing.T) {
	pool := &TransferPaths{}
	path := &transferPath{meter: newPathMeter()}
	pool.paths = []*transferPath{path}
	path.meter.windowAt = time.Now().Add(-time.Second)
	path.meter.down.Add(1 << 20)
	path.meter.recordTTFB(900 * time.Millisecond)
	pool.samplePaths(time.Now())
	if path.bytesPerSecond != 0 || path.samples != 0 || path.skippedWindows != 1 {
		t.Fatalf("peer-bound window was treated as throughput: %+v", path)
	}
}

func TestSamplePathsStopsWhenClosed(t *testing.T) {
	pool := &TransferPaths{closed: true}
	path := &transferPath{meter: newPathMeter()}
	pool.paths = []*transferPath{path}
	path.meter.windowAt = time.Now().Add(-time.Second)
	path.meter.down.Add(1 << 20)
	pool.samplePaths(time.Now())
	if path.bytesPerSecond != 0 {
		t.Fatal("closed pool published a sample")
	}
}

func TestMeterTrafficKeepsBaseTransport(t *testing.T) {
	client := newClient("127.0.0.1:1", Key("test"), nil)
	defer client.Close()
	base := client.Transport
	client.meterTraffic(newPathMeter())
	if client.Transport != base {
		t.Fatal("meter replaced the reusable base transport")
	}
	if _, ok := client.HTTP.Transport.(*meteredTransport); !ok {
		t.Fatal("meter was not installed on the http client")
	}
}

func TestSampleLoopStopsOnContext(t *testing.T) {
	pool := &TransferPaths{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { pool.sample(ctx); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("sampler ignored cancellation")
	}
}
