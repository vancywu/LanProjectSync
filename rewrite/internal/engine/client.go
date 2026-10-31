package engine

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const resumeLargeThreshold = 32 * 1024 * 1024

type Client struct {
	Address     string
	Key         []byte
	HTTP        *http.Client
	Transport   *http.Transport
	mu          sync.Mutex
	Fingerprint string
	Info        Info
	localIP     net.IP
	ifIndex     int
	bindErr     error
	paths       *TransferPaths
	dialContext func(context.Context, string, string) (net.Conn, error)
	overlay     bool
}

func NewClient(address, code string) *Client {
	return newClient(address, Key(code), nil)
}

// NewClientWithDialContext creates a client whose connections use a supplied
// application-owned network path. It is used for the embedded overlay, so only
// this client's traffic uses that path.
func NewClientWithDialContext(address, code string, dial func(context.Context, string, string) (net.Conn, error)) *Client {
	client := newClient(address, Key(code), nil)
	if dial != nil {
		client.dialContext = dial
		client.overlay = true
		client.Transport.DialContext = dial
	}
	return client
}

func newClient(address string, key []byte, localIP net.IP) *Client {
	address = strings.TrimSpace(address)
	if !strings.Contains(address, ":") {
		address = net.JoinHostPort(address, strconv.Itoa(Port))
	}
	c := &Client{Address: address, Key: append([]byte(nil), key...), localIP: append(net.IP(nil), localIP...)}
	tr := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}, DisableCompression: true, MaxIdleConns: 64, MaxIdleConnsPerHost: 64, IdleConnTimeout: 120 * time.Second}
	dialer := &net.Dialer{Timeout: 2 * time.Second, KeepAlive: 30 * time.Second}
	if len(localIP) > 0 {
		dialer.LocalAddr = &net.TCPAddr{IP: append(net.IP(nil), localIP...)}
	}
	tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		// Pin the socket to the adapter that owns this route. Copying the dialer
		// keeps concurrent dials from racing on Control when a path is rebound.
		dial := *dialer
		c.mu.Lock()
		index := c.ifIndex
		c.mu.Unlock()
		if index > 0 && interfaceBindEnabled() {
			dial.Control = func(_, addr string, raw syscall.RawConn) error {
				// A refused socket option must not break the transfer: the
				// dialer already binds the local address, which selects the
				// adapter on every supported platform.
				if bindErr := applyUnicastInterface(raw, index, network, addr); bindErr != nil {
					c.mu.Lock()
					c.bindErr = bindErr
					c.mu.Unlock()
				}
				return nil
			}
		}
		conn, err := dial.DialContext(ctx, network, address)
		if err == nil {
			if tcp, ok := conn.LocalAddr().(*net.TCPAddr); ok {
				c.mu.Lock()
				c.localIP = append(net.IP(nil), tcp.IP...)
				c.mu.Unlock()
			}
		}
		return conn, err
	}
	tr.TLSClientConfig.VerifyConnection = func(state tls.ConnectionState) error {
		c.mu.Lock()
		pin := c.Fingerprint
		c.mu.Unlock()
		if pin != "" && (len(state.PeerCertificates) == 0 || Digest(state.PeerCertificates[0].Raw) != pin) {
			return fmt.Errorf("设备证书已变化，请重新连接")
		}
		return nil
	}
	c.Transport = tr
	// Transfer duration is determined by file size and LAN throughput. A client
	// wide timeout silently aborts valid multi-hour transfers; operation context
	// cancellation and transport errors remain the termination mechanisms.
	c.HTTP = &http.Client{Transport: tr}
	return c
}
func (c *Client) Pin() string { c.mu.Lock(); defer c.mu.Unlock(); return c.Fingerprint }

func (c *Client) UsesOverlay() bool { return c != nil && c.overlay }

// ControlClient has an independent transport and no transfer-path retries.
// Non-idempotent terminal input must never be replayed after an ambiguous failure.
func (c *Client) ControlClient() *Client {
	c.mu.Lock()
	defer c.mu.Unlock()
	control := newClient(c.Address, c.Key, nil)
	if c.dialContext != nil {
		control.dialContext = c.dialContext
		control.overlay = c.overlay
		control.Transport.DialContext = c.dialContext
	}
	control.Fingerprint = c.Fingerprint
	return control
}
func (c *Client) Close() { c.Transport.CloseIdleConnections() }

// bindInterface pins new dials of this client to one adapter. It is best effort:
// when the platform refuses the socket option the dial still uses the bound
// local address, so routing keeps working.
func (c *Client) bindInterface(index int) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.ifIndex = index
	c.mu.Unlock()
}
func (c *Client) BindTransferPaths(paths *TransferPaths) {
	c.mu.Lock()
	c.paths = paths
	c.mu.Unlock()
}
func (c *Client) CurrentTransferPaths() *TransferPaths {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.paths
}

func (c *Client) Connect(ctx context.Context, identity any) (Info, error) {
	var info Info
	e := c.Call(ctx, "GET", "/info", identity, &info, "")
	if e == nil {
		c.Info = info
	}
	return info, e
}
func (c *Client) Manifest(ctx context.Context, id string, rules []string) (Manifest, []string, error) {
	return c.ManifestMode(ctx, id, rules, false)
}
func (c *Client) ManifestMode(ctx context.Context, id string, rules []string, quick bool) (Manifest, []string, error) {
	return c.ManifestSnapshot(ctx, id, rules, quick, "")
}

func (c *Client) ManifestSnapshot(ctx context.Context, id string, rules []string, quick bool, snapshotID string) (Manifest, []string, error) {
	query, _ := json.Marshal(rules)
	route := "/manifest/" + url.PathEscape(id) + "?excludes=" + url.QueryEscape(string(query))
	if quick {
		route += "&quick=1"
	}
	if snapshotID != "" {
		route += "&snapshot=" + url.QueryEscape(snapshotID)
	}
	var v struct {
		Manifest Manifest `json:"manifest"`
		Skipped  []string `json:"skipped_names"`
	}
	e := c.Call(ctx, "GET", route, nil, &v, "")
	return v.Manifest, v.Skipped, e
}

func (c *Client) CreateSourceSnapshot(ctx context.Context, project string) (string, error) {
	body := []byte(`{}`)
	res, nonce, err := c.request(ctx, http.MethodPost, "/snapshot/"+url.PathEscape(project), bytes.NewReader(body), int64(len(body)), Digest(body), "", "")
	if err != nil {
		return "", err
	}
	if res.StatusCode != http.StatusOK {
		responseErr := c.response(res, nonce, nil)
		if res.Header.Get("X-LPS-Snapshot-Unsupported") == "network" {
			return "", fmt.Errorf("%w：%v", ErrVSSNetworkPath, responseErr)
		}
		if responseErr != nil {
			return "", responseErr
		}
		return "", fmt.Errorf("对端快照请求失败")
	}
	var v struct {
		ID string `json:"id"`
	}
	if err := c.response(res, nonce, &v); err != nil {
		return "", err
	}
	if v.ID == "" {
		return "", fmt.Errorf("对端未返回快照编号")
	}
	return v.ID, nil
}

func (c *Client) DeleteSourceSnapshot(ctx context.Context, id string) error {
	if id == "" {
		return nil
	}
	return c.Call(ctx, http.MethodDelete, "/snapshot/"+url.PathEscape(id), nil, nil, "")
}

func (c *Client) UpdateManifest(ctx context.Context, product string) ([]byte, error) {
	if product != "lan-project-sync" && product != "lan-project-sync-frontend" {
		return nil, fmt.Errorf("更新产品无效")
	}
	var v struct {
		Manifest json.RawMessage `json:"manifest"`
	}
	if err := c.Call(ctx, http.MethodGet, "/updates/manifest?product="+url.QueryEscape(product), nil, &v, ""); err != nil {
		return nil, err
	}
	if len(v.Manifest) == 0 || len(v.Manifest) > 256*1024 {
		return nil, fmt.Errorf("对端更新清单无效")
	}
	return append([]byte(nil), v.Manifest...), nil
}

func (c *Client) UpdateChunk(ctx context.Context, product, manifest string, index int, expectedLength int64) ([]byte, error) {
	if (product != "lan-project-sync" && product != "lan-project-sync-frontend") || len(manifest) != 64 || index < 0 || expectedLength <= 0 || expectedLength > Chunk {
		return nil, fmt.Errorf("更新分块请求无效")
	}
	route := "/updates/chunk?product=" + url.QueryEscape(product) + "&manifest=" + url.QueryEscape(manifest) + "&index=" + strconv.Itoa(index)
	res, nonce, err := c.request(ctx, http.MethodGet, route, bytes.NewReader(nil), 0, Digest(nil), "", "")
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, expectedLength+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > expectedLength {
		return nil, fmt.Errorf("对端更新分块过大")
	}
	fp := Digest(res.TLS.PeerCertificates[0].Raw)
	if !sameProof(responseProof(c.Key, nonce, res.StatusCode, Digest(data), fp), proofFromResponse(res)) {
		return nil, fmt.Errorf("对端更新分块校验失败")
	}
	c.mu.Lock()
	if c.Fingerprint != "" && c.Fingerprint != fp {
		c.mu.Unlock()
		return nil, fmt.Errorf("设备证书已变化，请重新连接")
	}
	c.Fingerprint = fp
	c.mu.Unlock()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		var v struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(data, &v)
		if v.Error == "" {
			v.Error = "对端更新分块暂不可用"
		}
		return nil, fmt.Errorf("%s", v.Error)
	}
	if int64(len(data)) != expectedLength {
		return nil, fmt.Errorf("对端更新分块长度不匹配")
	}
	return data, nil
}
