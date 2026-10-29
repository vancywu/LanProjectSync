package engine

import (
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// pathSampleInterval is how often byte counters are collapsed into a rate
// sample. It is short enough to react to a Wi-Fi fade within a second and long
// enough that a single 8 MiB chunk is not treated as a capacity measurement.
const pathSampleInterval = 500 * time.Millisecond

// pathMeter counts bytes that actually crossed the socket for one transfer
// path. It wraps the path's http.RoundTripper so every request shape (single
// chunk, batch pack, delta patch) is measured without changing call sites.
//
// The split between "bytes moved" and "time to first byte" exists because a
// receiver writing a slow disk, scanning a file or verifying a hash delays the
// response without making the link slower. Sampling that as throughput would
// teach the scheduler to avoid a healthy path.
type pathMeter struct {
	up   atomic.Int64
	down atomic.Int64

	mu       sync.Mutex
	requests int
	ttfbSum  time.Duration
	windowAt time.Time
}

func newPathMeter() *pathMeter { return &pathMeter{windowAt: time.Now()} }

// meterWindow is one sampling interval of delivered traffic.
type meterWindow struct {
	up       int64
	down     int64
	requests int
	ttfb     time.Duration
	elapsed  time.Duration
}

func (w meterWindow) bytes() int64 { return w.up + w.down }

// validForRate rejects windows that say nothing about link throughput: an idle
// window, or a download window dominated by waiting for the peer to produce the
// first byte.
func (w meterWindow) validForRate() bool {
	if w.bytes() <= 0 || w.elapsed <= 0 {
		return false
	}
	if w.requests > 0 && w.down >= w.up {
		average := w.ttfb / time.Duration(w.requests)
		if average > w.elapsed/2 {
			return false
		}
	}
	return true
}

func (m *pathMeter) recordTTFB(d time.Duration) {
	m.mu.Lock()
	m.requests++
	m.ttfbSum += d
	m.mu.Unlock()
}

// drain returns the traffic observed since the previous drain and starts a new
// window. Counters use Swap so concurrent readers cannot double count, and the
// mutex only guards the TTFB summary.
func (m *pathMeter) drain(now time.Time) meterWindow {
	w := meterWindow{up: m.up.Swap(0), down: m.down.Swap(0)}
	m.mu.Lock()
	w.requests = m.requests
	w.ttfb = m.ttfbSum
	m.requests, m.ttfbSum = 0, 0
	start := m.windowAt
	m.windowAt = now
	m.mu.Unlock()
	if start.IsZero() {
		start = now
	}
	w.elapsed = now.Sub(start)
	return w
}

type meteredReadCloser struct {
	inner *meterCountingReader
	close func() error
}

func (r *meteredReadCloser) Read(p []byte) (int, error) { return r.inner.Read(p) }
func (r *meteredReadCloser) Close() error               { return r.close() }

type meterCountingReader struct {
	reader interface {
		Read([]byte) (int, error)
	}
	counter *atomic.Int64
}

func (r *meterCountingReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	if n > 0 {
		r.counter.Add(int64(n))
	}
	return n, err
}

// meteredTransport records upload and download bytes for one path.
type meteredTransport struct {
	base  http.RoundTripper
	meter *pathMeter
}

func (t *meteredTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	started := time.Now()
	if req.Body != nil && req.Body != http.NoBody {
		req.Body = &meteredReadCloser{
			inner: &meterCountingReader{reader: req.Body, counter: &t.meter.up},
			close: req.Body.Close,
		}
	}
	res, err := t.base.RoundTrip(req)
	if err != nil {
		return res, err
	}
	t.meter.recordTTFB(time.Since(started))
	if res.Body != nil {
		res.Body = &meteredReadCloser{
			inner: &meterCountingReader{reader: res.Body, counter: &t.meter.down},
			close: res.Body.Close,
		}
	}
	return res, nil
}

// meterTraffic installs the counting transport. The base transport stays in
// Client.Transport so CloseIdleConnections keeps working.
func (c *Client) meterTraffic(meter *pathMeter) {
	if c == nil || meter == nil {
		return
	}
	c.mu.Lock()
	base := c.Transport
	c.HTTP.Transport = &meteredTransport{base: base, meter: meter}
	c.mu.Unlock()
}
