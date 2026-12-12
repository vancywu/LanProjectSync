//go:build !nonetbird

package netbird

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/netbirdio/netbird/client/embed"

	"lanprojectsync/internal/engine"
)

type settings struct {
	ManagementURL         string `json:"management_url,omitempty"`
	DeviceName            string `json:"device_name,omitempty"`
	IdentityManagementURL string `json:"identity_management_url,omitempty"`
}

type Manager struct {
	mu            sync.Mutex
	opMu          sync.Mutex
	dir           string
	settings      settings
	view          View
	client        *embed.Client
	listener      net.Listener
	listenerPort  int
	listenerServe ServeFunc
	stopPoll      context.CancelFunc
	changed       func()
}

type managedListener struct {
	net.Listener
	onClose func()
}

func (l *managedListener) Close() error {
	err := l.Listener.Close()
	l.onClose()
	return err
}

func New(dataDir string, changed func()) *Manager {
	dir := filepath.Join(dataDir, "integrations", "netbird")
	m := &Manager{
		dir:     dir,
		changed: changed,
		view:    View{Status: "未启动", Peers: []Peer{}},
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "manager.json")); err == nil {
		_ = json.Unmarshal(raw, &m.settings)
	}
	if strings.TrimSpace(m.settings.DeviceName) == "" {
		m.settings.DeviceName = defaultDeviceName()
	}
	m.view.ManagementURL = m.settings.ManagementURL
	m.view.DeviceName = m.settings.DeviceName
	m.view.HasIdentity = m.hasIdentityFile()
	return m
}

func defaultDeviceName() string {
	host, err := os.Hostname()
	if err != nil || strings.TrimSpace(host) == "" {
		return "GeneralStore"
	}
	return "GeneralStore-" + strings.TrimSpace(host)
}

func (m *Manager) View() View {
	m.mu.Lock()
	defer m.mu.Unlock()
	v := m.view
	v.Peers = append([]Peer{}, m.view.Peers...)
	return v
}

func (m *Manager) hasIdentityFile() bool {
	_, err := os.Stat(filepath.Join(m.dir, "private-key.dat"))
	return err == nil
}

func (m *Manager) saveSettingsLocked() error {
	if err := os.MkdirAll(m.dir, 0700); err != nil {
		return err
	}
	return engine.AtomicJSON(filepath.Join(m.dir, "manager.json"), m.settings)
}

func (m *Manager) setError(message string) {
	m.mu.Lock()
	m.view.Error = message
	m.view.Busy = false
	if message != "" {
		m.view.Status = "需要处理"
	}
	m.mu.Unlock()
	m.signal()
}

func (m *Manager) signal() {
	if m.changed != nil {
		m.changed()
	}
}

func normalizeManagementURL(value string) (string, error) {
	value = strings.TrimRight(strings.TrimSpace(value), "/")
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return "", errors.New("管理地址必须是有效的 HTTPS 地址，例如 https://net.example.com")
	}
	return value, nil
}

func (m *Manager) Start(ctx context.Context, managementURL, deviceName, setupKey string, port int, serve ServeFunc) (result error) {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	if serve == nil || port < 1 || port > 65535 {
		return errors.New("同步服务尚未就绪")
	}
	managementURL, err := normalizeManagementURL(managementURL)
	if err != nil {
		return err
	}
	deviceName = strings.TrimSpace(deviceName)
	if deviceName == "" {
		deviceName = defaultDeviceName()
	}
	if len([]rune(deviceName)) > 128 {
		return errors.New("设备名称不能超过 128 个字符")
	}
	m.mu.Lock()
	if m.view.Active {
		m.mu.Unlock()
		return nil
	}
	if m.view.Busy {
		m.mu.Unlock()
		return errors.New("异地组网操作正在进行")
	}
	keyPath := filepath.Join(m.dir, "private-key.dat")
	_, keyErr := os.Stat(keyPath)
	hasIdentity := keyErr == nil
	if hasIdentity && m.settings.IdentityManagementURL != "" && !strings.EqualFold(managementURL, m.settings.IdentityManagementURL) {
		m.mu.Unlock()
		return errors.New("已保存的本机身份属于另一个管理地址，请先停止并清除本机身份")
	}
	if !hasIdentity && strings.TrimSpace(setupKey) == "" {
		m.mu.Unlock()
		return errors.New("首次加入需要输入 NetBird Setup Key")
	}
	m.settings.ManagementURL = managementURL
	m.settings.DeviceName = deviceName
	m.view.ManagementURL = managementURL
	m.view.DeviceName = deviceName
	m.view.Busy = true
	m.view.Error = ""
	m.view.Status = "正在连接管理服务"
	m.mu.Unlock()
	m.signal()
	defer func() {
		if result != nil {
			m.mu.Lock()
			m.view.Busy = false
			m.view.Error = result.Error()
			m.view.Status = "连接失败"
			m.mu.Unlock()
			m.signal()
		}
	}()
	if err := m.saveSettings(); err != nil {
		return fmt.Errorf("保存异地组网设置失败：%w", err)
	}

	privateKey := ""
	if hasIdentity {
		protected, err := os.ReadFile(keyPath)
		if err != nil {
			return fmt.Errorf("读取本机身份失败：%w", err)
		}
		plain, err := unprotect(protected)
		if err != nil {
			return fmt.Errorf("解密本机身份失败；可清除本机身份后重新加入：%w", err)
		}
		privateKey = string(plain)
		for i := range plain {
			plain[i] = 0
		}
		if privateKey == "" {
			return errors.New("本机身份文件为空；请清除本机身份后重新加入")
		}
	}
	defer func() { privateKey = ""; setupKey = "" }()
	options := embed.Options{
		DeviceName:          deviceName,
		ManagementURL:       managementURL,
		LogOutput:           io.Discard,
		LogLevel:            "warn",
		DisableClientRoutes: true,
	}
	if hasIdentity {
		options.PrivateKey = privateKey
	} else {
		options.SetupKey = strings.TrimSpace(setupKey)
	}
	client, err := embed.New(options)
	if err != nil {
		return fmt.Errorf("初始化 NetBird 失败：%w", err)
	}
	startCtx, cancelStart := context.WithTimeout(ctx, 60*time.Second)
	err = client.Start(startCtx)
	cancelStart()
	if err != nil {
		_ = stopClient(client)
		return fmt.Errorf("连接 NetBird 失败：%w", err)
	}
	config, err := client.GetConfig()
	if err != nil {
		_ = stopClient(client)
		return fmt.Errorf("读取 NetBird 本机身份失败：%w", err)
	}
	if strings.TrimSpace(config.PrivateKey) == "" {
		_ = stopClient(client)
		return errors.New("NetBird 未返回本机身份密钥")
	}
	if !hasIdentity || m.settings.IdentityManagementURL == "" {
		m.mu.Lock()
		m.settings.IdentityManagementURL = managementURL
		m.mu.Unlock()
		if err := m.saveSettings(); err != nil {
			_ = stopClient(client)
			return fmt.Errorf("保存本机身份设置失败：%w", err)
		}
	}
	if !hasIdentity {
		if err := m.savePrivateKey(config.PrivateKey); err != nil {
			_ = stopClient(client)
			return fmt.Errorf("加密保存本机身份失败：%w", err)
		}
		m.mu.Lock()
		m.view.HasIdentity = true
		m.mu.Unlock()
		m.signal()
	}

	listener, err := client.ListenTCP(net.JoinHostPort("", fmt.Sprint(port)))
	if err != nil {
		_ = stopClient(client)
		return fmt.Errorf("开启异地同步入口失败：%w", err)
	}
	if err := m.serveListener(listener, serve); err != nil {
		_ = stopClient(client)
		return err
	}

	m.mu.Lock()
	m.client = client
	m.listenerPort = port
	m.listenerServe = serve
	m.settings.IdentityManagementURL = managementURL
	m.view.ManagementURL = managementURL
	m.view.DeviceName = deviceName
	m.view.HasIdentity = true
	m.view.Active = true
	m.view.Busy = false
	m.view.Error = ""
	m.view.Status = "正在同步设备列表"
	pollCtx, cancelPoll := context.WithCancel(context.Background())
	m.stopPoll = cancelPoll
	m.mu.Unlock()
	m.signal()
	m.refreshStatus(client)
	go m.poll(pollCtx, client)
	return nil
}

func (m *Manager) saveSettings() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.saveSettingsLocked()
}

func (m *Manager) savePrivateKey(key string) error {
	plain := []byte(key)
	protected, err := protect(plain)
	for i := range plain {
		plain[i] = 0
	}
	if err != nil {
		return err
	}
	if err := os.MkdirAll(m.dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(m.dir, ".netbird-key-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err = tmp.Write(protected); err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return replacePrivateFile(name, filepath.Join(m.dir, "private-key.dat"))
}

func stopClient(client *embed.Client) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return client.Stop(ctx)
}

func (m *Manager) poll(ctx context.Context, client *embed.Client) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.refreshStatus(client)
			m.restoreListener(client)
		}
	}
}

func (m *Manager) restoreListener(client *embed.Client) {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	m.mu.Lock()
	if m.client != client || m.listener != nil || m.listenerServe == nil {
		m.mu.Unlock()
		return
	}
	port, serve := m.listenerPort, m.listenerServe
	m.mu.Unlock()

	_ = m.attachListener(client, port, serve)
}

func (m *Manager) Refresh() error {
	m.mu.Lock()
	client := m.client
	m.mu.Unlock()
	if client == nil {
		return errors.New("请先连接 NetBird")
	}
	m.refreshStatus(client)
	return nil
}

func (m *Manager) refreshStatus(client *embed.Client) {
	full, err := client.Status()
	if err != nil {
		return
	}
	peers := make([]Peer, 0, len(full.Peers))
	for _, state := range full.Peers {
		ip := strings.TrimSpace(state.IP)
		if ip == "" {
			ip = strings.TrimSpace(state.IPv6)
		}
		if ip == "" {
			continue
		}
		name := strings.TrimSpace(state.FQDN)
		if name == "" {
			name = ip
		}
		peers = append(peers, Peer{Name: name, IP: ip, Connected: state.ConnStatus == embed.PeerStatusConnected, Relayed: state.Relayed})
	}
	sort.Slice(peers, func(i, j int) bool {
		if peers[i].Name == peers[j].Name {
			return peers[i].IP < peers[j].IP
		}
		return peers[i].Name < peers[j].Name
	})
	status := "正在重连"
	if full.ManagementState.Connected && full.SignalState.Connected {
		status = "已连接"
	}
	message := ""
	if full.ManagementState.Error != nil {
		message = full.ManagementState.Error.Error()
	} else if full.SignalState.Error != nil {
		message = full.SignalState.Error.Error()
	}
	m.mu.Lock()
	if m.client == client && m.view.Active {
		if m.listener == nil && status == "已连接" {
			status = "正在恢复同步入口"
		}
		m.view.ManagementConnected = full.ManagementState.Connected
		m.view.SignalConnected = full.SignalState.Connected
		m.view.IP = strings.TrimSpace(full.LocalPeerState.IP)
		m.view.Peers = peers
		m.view.Status = status
		m.view.Error = message
		m.view.Updated = time.Now().Unix()
	}
	m.mu.Unlock()
	m.signal()
}

func (m *Manager) Stop(ctx context.Context) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.mu.Lock()
	if m.client == nil {
		m.view.Active = false
		m.view.Busy = false
		m.view.ManagementConnected = false
		m.view.SignalConnected = false
		m.view.IP = ""
		m.view.Peers = []Peer{}
		m.view.Status = "已停止"
		m.view.Error = ""
		m.view.Updated = time.Now().Unix()
		m.mu.Unlock()
		m.signal()
		return nil
	}
	m.view.Busy = true
	m.view.Status = "正在断开"
	listener := m.listener
	client := m.client
	cancelPoll := m.stopPoll
	m.client = nil
	m.listener = nil
	m.listenerPort = 0
	m.listenerServe = nil
	m.stopPoll = nil
	m.mu.Unlock()
	m.signal()
	if cancelPoll != nil {
		cancelPoll()
	}
	if listener != nil {
		_ = listener.Close()
	}
	err := client.Stop(ctx)
	m.mu.Lock()
	m.view.Active = false
	m.view.Busy = false
	m.view.ManagementConnected = false
	m.view.SignalConnected = false
	m.view.IP = ""
	m.view.Peers = []Peer{}
	m.view.Updated = time.Now().Unix()
	if err != nil {
		m.view.Status = "断开时遇到问题"
		m.view.Error = err.Error()
	} else {
		m.view.Status = "已停止"
		m.view.Error = ""
	}
	m.mu.Unlock()
	m.signal()
	return err
}

func (m *Manager) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_ = m.Stop(ctx)
}

// Rebind attaches the running embedded listener to a replacement sync service.
// It is used when the user changes the local synchronization port.
func (m *Manager) Rebind(port int, serve ServeFunc) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	if serve == nil || port < 1 || port > 65535 {
		return errors.New("同步服务尚未就绪")
	}
	m.mu.Lock()
	client := m.client
	old := m.listener
	if client == nil {
		m.mu.Unlock()
		return nil
	}
	m.listener = nil
	m.listenerPort = port
	m.listenerServe = serve
	m.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	return m.attachListener(client, port, serve)
}

func (m *Manager) attachListener(client *embed.Client, port int, serve ServeFunc) error {
	listener, err := client.ListenTCP(net.JoinHostPort("", fmt.Sprint(port)))
	if err != nil {
		m.setError("异地同步入口重建失败：" + err.Error())
		return err
	}
	if err := m.serveListener(listener, serve); err != nil {
		m.setError("异地同步入口重建失败：" + err.Error())
		return err
	}
	m.mu.Lock()
	if m.client == client && m.listener != nil {
		m.view.Error = ""
		if m.view.ManagementConnected && m.view.SignalConnected {
			m.view.Status = "已连接"
		}
	}
	m.mu.Unlock()
	m.signal()
	return nil
}

// Serve closes the listener when its accept loop exits. Clear the matching
// listener so the status loop can attach a replacement.
func (m *Manager) serveListener(listener net.Listener, serve ServeFunc) error {
	tracked := &managedListener{Listener: listener}
	tracked.onClose = func() {
		m.mu.Lock()
		if m.listener == tracked {
			m.listener = nil
		}
		m.mu.Unlock()
	}
	m.mu.Lock()
	m.listener = tracked
	m.mu.Unlock()
	if err := serve(tracked); err != nil {
		_ = tracked.Close()
		return err
	}
	return nil
}

func (m *Manager) DialerForAddress(address string) (func(context.Context, string, string) (net.Conn, error), bool) {
	host, _, err := net.SplitHostPort(strings.TrimSpace(address))
	if err != nil {
		host = strings.Trim(strings.TrimSpace(address), "[]")
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return nil, false
	}
	m.mu.Lock()
	client := m.client
	if client != nil {
		for _, peer := range m.view.Peers {
			peerIP, parseErr := netip.ParseAddr(peer.IP)
			if parseErr == nil && peerIP == ip {
				m.mu.Unlock()
				return client.DialContext, true
			}
		}
	}
	m.mu.Unlock()
	return nil, false
}

func (m *Manager) ClearIdentity() error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.mu.Lock()
	if m.client != nil || m.view.Busy {
		m.mu.Unlock()
		return errors.New("请先停止异地组网，再清除本机身份")
	}
	keyPath := filepath.Join(m.dir, "private-key.dat")
	m.mu.Unlock()
	if err := os.Remove(keyPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("删除本机身份失败：%w", err)
	}
	m.mu.Lock()
	m.settings.IdentityManagementURL = ""
	m.view.HasIdentity = false
	m.view.IP = ""
	m.view.Peers = []Peer{}
	m.view.Error = ""
	m.view.Status = "本机身份已清除"
	err := m.saveSettingsLocked()
	m.mu.Unlock()
	m.signal()
	if err != nil {
		return fmt.Errorf("保存身份状态失败：%w", err)
	}
	return nil
}

// Reload forgets in-memory settings after the application data directory has
// been reset. The previously registered NetBird peer remains on the server.
func (m *Manager) Reload() error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.mu.Lock()
	if m.client != nil {
		m.mu.Unlock()
		return errors.New("请先停止异地组网")
	}
	m.settings = settings{}
	if raw, err := os.ReadFile(filepath.Join(m.dir, "manager.json")); err == nil {
		_ = json.Unmarshal(raw, &m.settings)
	}
	if strings.TrimSpace(m.settings.DeviceName) == "" {
		m.settings.DeviceName = defaultDeviceName()
	}
	m.view = View{ManagementURL: m.settings.ManagementURL, DeviceName: m.settings.DeviceName, HasIdentity: m.hasIdentityFile(), Status: "未启动", Peers: []Peer{}}
	m.mu.Unlock()
	m.signal()
	return nil
}
