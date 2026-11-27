package ayakaleaf

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	ToolkitURL     = "https://github.com/ayaka-notes/toolkit.git"
	ReleaseAPI     = "https://api.github.com/repos/ayaka-notes/ayakaleaf-pro/releases/latest"
	ReleasePage    = "https://github.com/ayaka-notes/ayakaleaf-pro/releases"
	ImageName      = "ghcr.io/ayaka-notes/overleaf-pro"
	GitBridgeImage = "ghcr.io/ayaka-notes/overleaf-pro/git-bridge"
	defaultPort    = 18080
	probeInterval  = time.Minute
	appDistroName  = "GeneralStore-Ayakaleaf"
)

var (
	ErrUnsupported = errors.New("Ayakaleaf 管理目前仅支持 Windows + WSL2")
	versionPattern = regexp.MustCompile(`^([0-9]+)\.([0-9]+)\.([0-9]+)$`)
	backupPattern  = regexp.MustCompile(`^ayakaleaf-[0-9]{8}-[0-9]{6}-(manual|preupdate|before-restore)\.tar\.gz$`)
)

type Backup struct {
	ID string `json:"id"`
}

// View is intentionally free of Toolkit secrets and environment-file values.
type View struct {
	Supported              bool     `json:"supported"`
	Checked                bool     `json:"checked"`
	BackgroundCheckEnabled bool     `json:"background_check_enabled"`
	EnvironmentReady       bool     `json:"environment_ready"`
	Distro                 string   `json:"distro"`
	DistroInstalled        bool     `json:"distro_installed"`
	DockerInstalled        bool     `json:"docker_installed"`
	DockerReady            bool     `json:"docker_ready"`
	ToolkitReady           bool     `json:"toolkit_ready"`
	Installed              bool     `json:"installed"`
	Running                bool     `json:"running"`
	Busy                   bool     `json:"busy"`
	Operation              string   `json:"operation"`
	Status                 string   `json:"status"`
	Error                  string   `json:"error"`
	URL                    string   `json:"url"`
	LANURLs                []string `json:"lan_urls"`
	LANEnabled             bool     `json:"lan_enabled"`
	Port                   int      `json:"port"`
	CurrentVersion         string   `json:"current_version"`
	LatestVersion          string   `json:"latest_version"`
	UpdateAvailable        bool     `json:"update_available"`
	ReleaseURL             string   `json:"release_url"`
	ReleaseNotes           string   `json:"release_notes"`
	PublishedAt            string   `json:"published_at"`
	LastChecked            int64    `json:"last_checked"`
	Backups                []Backup `json:"backups"`
	Logs                   []string `json:"logs"`
}

type savedState struct {
	Distro                 string `json:"distro,omitempty"`
	Port                   int    `json:"port,omitempty"`
	LAN                    bool   `json:"lan_enabled,omitempty"`
	BackgroundCheckEnabled bool   `json:"background_check_enabled,omitempty"`
}

type release struct {
	TagName     string    `json:"tag_name"`
	Name        string    `json:"name"`
	Body        string    `json:"body"`
	HTMLURL     string    `json:"html_url"`
	PublishedAt time.Time `json:"published_at"`
	Draft       bool      `json:"draft"`
	Prerelease  bool      `json:"prerelease"`
}

type Manager struct {
	mu          sync.Mutex
	refreshMu   sync.Mutex
	actionMu    sync.Mutex
	saveMu      sync.Mutex
	keepAliveMu sync.Mutex
	dataDir     string
	statePath   string
	saved       savedState
	view        View
	changed     func()
	client      *http.Client
	keepAlive   *distroKeepAlive
}

type distroKeepAlive struct {
	done <-chan struct{}
	kill func()
}

func New(dataDir string, changed func()) *Manager {
	dir := filepath.Join(dataDir, "integrations", "ayakaleaf-pro")
	supported := platformSupported(context.Background()) == nil
	m := &Manager{
		dataDir:   dir,
		statePath: filepath.Join(dir, "manager.json"),
		changed:   changed,
		client: &http.Client{
			Timeout:       20 * time.Second,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
		},
		view: View{Supported: supported, Port: defaultPort, Status: "尚未检查运行环境", Backups: []Backup{}, Logs: []string{}, LANURLs: []string{}},
	}
	if raw, err := os.ReadFile(m.statePath); err == nil {
		_ = json.Unmarshal(raw, &m.saved)
	}
	if m.saved.Port < 1 || m.saved.Port > 65535 {
		m.saved.Port = choosePort(defaultPort)
	}
	m.view.Distro = appDistroName
	m.saved.Distro = appDistroName
	m.view.Port = m.saved.Port
	m.view.LANEnabled = m.saved.LAN
	m.view.BackgroundCheckEnabled = m.saved.BackgroundCheckEnabled
	m.view.LANURLs = m.localURLs(m.saved.Port)
	return m
}

func (m *Manager) Start(ctx context.Context) {
	go func() {
		m.mu.Lock()
		enabled := m.saved.BackgroundCheckEnabled
		m.mu.Unlock()
		if enabled {
			_ = m.Refresh(ctx)
		}
		ticker := time.NewTicker(probeInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.mu.Lock()
				enabled, busy := m.saved.BackgroundCheckEnabled, m.view.Busy
				m.mu.Unlock()
				if enabled && !busy {
					_ = m.Refresh(ctx)
				}
			}
		}
	}()
}

func (m *Manager) SetBackgroundCheck(ctx context.Context, enabled bool) error {
	m.mu.Lock()
	previous := m.saved.BackgroundCheckEnabled
	m.saved.BackgroundCheckEnabled = enabled
	m.view.BackgroundCheckEnabled = enabled
	m.mu.Unlock()
	if err := m.save(); err != nil {
		m.mu.Lock()
		m.saved.BackgroundCheckEnabled = previous
		m.view.BackgroundCheckEnabled = previous
		m.mu.Unlock()
		m.signal()
		return err
	}
	if enabled {
		m.addLog("已启用 Ayakaleaf 后台 WSL 状态检查（每分钟一次）")
	} else {
		m.addLog("已关闭 Ayakaleaf 后台 WSL 状态检查")
	}
	if enabled {
		go func() {
			m.mu.Lock()
			stillEnabled, busy := m.saved.BackgroundCheckEnabled, m.view.Busy
			m.mu.Unlock()
			if stillEnabled && !busy {
				_ = m.Refresh(ctx)
			}
		}()
	}
	return nil
}

func (m *Manager) View() View {
	m.mu.Lock()
	defer m.mu.Unlock()
	v := m.view
	// Keep empty collections as JSON arrays. The web UI maps over these fields
	// on first render, before Ayakaleaf has been checked or installed.
	v.LANURLs = append([]string{}, m.view.LANURLs...)
	v.Backups = append([]Backup{}, m.view.Backups...)
	v.Logs = append([]string{}, m.view.Logs...)
	return v
}

func (m *Manager) Busy() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.view.Busy
}

func (m *Manager) Refresh(ctx context.Context) error {
	m.refreshMu.Lock()
	defer m.refreshMu.Unlock()
	if err := platformSupported(ctx); err != nil {
		m.mu.Lock()
		m.view.Supported = false
		m.view.Checked = true
		m.view.EnvironmentReady = false
		m.view.DistroInstalled = false
		m.view.DockerInstalled = false
		m.view.DockerReady = false
		m.view.Running = false
		m.view.Status = "需要 Windows 10/11 和 WSL2"
		m.view.Error = ""
		m.mu.Unlock()
		m.signal()
		return err
	}

	distro := appDistroName
	present, err := appDistroPresent(ctx, m.dataDir)
	if err != nil {
		m.mu.Lock()
		m.view.Supported = true
		m.view.Checked = true
		m.view.EnvironmentReady = false
		m.view.DistroInstalled = false
		m.view.DockerInstalled = false
		m.view.DockerReady = false
		m.view.Running = false
		m.view.Distro = distro
		m.view.Status = "独立运行环境不可用"
		m.view.Error = err.Error()
		m.mu.Unlock()
		m.signal()
		return err
	}
	if !present {
		m.mu.Lock()
		m.saved.Distro = distro
		m.view.Supported = true
		m.view.Checked = true
		m.view.EnvironmentReady = false
		m.view.DistroInstalled = false
		m.view.DockerInstalled = false
		m.view.DockerReady = false
		m.view.ToolkitReady = false
		m.view.Installed = false
		m.view.Running = false
		m.view.Distro = distro
		m.view.Status = "独立运行环境尚未安装"
		m.view.Error = ""
		m.mu.Unlock()
		m.signal()
		return nil
	}
	m.mu.Lock()
	m.saved.Distro = distro
	m.view.DistroInstalled = true
	m.view.Distro = distro
	m.mu.Unlock()
	_ = m.save()

	wasRunning, _ := distroRunning(ctx, distro)
	probe, err := m.runWSLProbe(ctx, distro, probeScript(), 15*time.Second)
	if err != nil {
		m.mu.Lock()
		m.view.Supported = true
		m.view.Checked = true
		m.view.EnvironmentReady = false
		m.view.DockerReady = false
		m.view.Running = false
		m.view.Distro = distro
		m.view.Status = "独立 WSL 或 Docker 服务尚未就绪"
		m.view.Error = friendlyWSLError(err)
		m.mu.Unlock()
		m.signal()
		return err
	}

	fields := parseFields(probe)
	gitReady := fields["git"] == "1"
	dockerInstalled := fields["docker_installed"] == "1"
	composeInstalled := fields["compose"] == "1"
	dockerReady := dockerInstalled && composeInstalled && fields["daemon"] == "1"
	toolkitReady := fields["toolkit"] == "1"
	installed := fields["installed"] == "1"
	port := parsePort(fields["port"], m.saved.Port)
	lan := fields["lan"] == "1"
	currentVersion := strings.TrimSpace(fields["version"])
	if !versionPattern.MatchString(currentVersion) {
		currentVersion = ""
	}
	running := installed && dockerReady && m.urlReady(port)

	m.mu.Lock()
	m.saved.Distro = distro
	m.saved.Port = port
	m.saved.LAN = lan
	m.view.Supported = true
	m.view.Checked = true
	m.view.Distro = distro
	m.view.DistroInstalled = true
	m.view.EnvironmentReady = gitReady && dockerInstalled && composeInstalled
	m.view.DockerInstalled = dockerInstalled
	m.view.DockerReady = dockerReady
	m.view.ToolkitReady = toolkitReady
	m.view.Installed = installed
	m.view.Running = running
	m.view.Port = port
	m.view.LANEnabled = lan
	m.view.CurrentVersion = currentVersion
	m.view.UpdateAvailable = isNewer(m.view.LatestVersion, currentVersion)
	m.view.URL = fmt.Sprintf("http://127.0.0.1:%d/", port)
	m.view.LANURLs = m.localURLs(port)
	m.view.Backups = parseBackups(probe)
	m.view.Error = ""
	switch {
	case !gitReady:
		m.view.Status = "独立环境中缺少 Git；请重新初始化运行环境"
	case !dockerInstalled || !composeInstalled:
		m.view.Status = "Docker 尚未安装；可以在此页面重新安装"
	case !toolkitReady:
		m.view.Status = "运行环境已就绪，可以初始化 Ayakaleaf Pro"
	case !installed:
		m.view.Status = "Toolkit 已下载，配置尚未完成"
	case running:
		m.view.Status = "服务正在运行"
	case !dockerReady:
		m.view.Status = "Docker 已安装，服务当前已停止"
	default:
		m.view.Status = "服务已安装，当前已停止"
	}
	m.mu.Unlock()
	_ = m.save()
	if !wasRunning && !running && !dockerReady && !m.hasActiveKeepAlive() {
		// Terminate distro started transiently by probeScript so idle checks don't keep WSL resident.
		_ = terminateDistroRuntime(context.Background(), distro)
	}
	m.signal()
	return nil
}

func (m *Manager) RefreshNow(ctx context.Context) error {
	return m.launchNoRefresh(ctx, "正在检查运行环境", func(ctx context.Context) error {
		_ = m.Refresh(ctx)
		return nil
	})
}

func (m *Manager) launch(ctx context.Context, operation string, work func(context.Context) error) error {
	return m.launchInternal(ctx, operation, "", true, work)
}

func (m *Manager) launchNoRefresh(ctx context.Context, operation string, work func(context.Context) error) error {
	return m.launchInternal(ctx, operation, "", false, work)
}

func (m *Manager) launchWithDetail(ctx context.Context, operation, detail string, work func(context.Context) error) error {
	return m.launchInternal(ctx, operation, detail, true, work)
}

func (m *Manager) launchInternal(ctx context.Context, operation, detail string, refreshAfter bool, work func(context.Context) error) error {
	if !m.actionMu.TryLock() {
		return errors.New("Ayakaleaf Pro 正在执行另一个操作")
	}
	m.mu.Lock()
	m.view.Busy = true
	m.view.Operation = operation
	m.view.Status = operation
	m.view.Error = ""
	if detail != "" {
		m.view.Logs = appendLimited(m.view.Logs, detail, 200)
	}
	m.mu.Unlock()
	m.signal()
	go func() {
		defer m.actionMu.Unlock()
		err := work(ctx)
		if err != nil {
			m.mu.Lock()
			m.view.Logs = appendLimited(m.view.Logs, err.Error(), 200)
			m.mu.Unlock()
		}
		if refreshAfter {
			_ = m.Refresh(context.Background())
		}
		m.mu.Lock()
		m.view.Busy = false
		m.view.Operation = ""
		if err != nil {
			m.view.Error = err.Error()
			m.view.Status = "操作未完成"
		} else {
			m.view.Error = ""
		}
		m.mu.Unlock()
		m.signal()
	}()
	return nil
}

func (m *Manager) setOperation(operation, detail string) {
	m.mu.Lock()
	m.view.Operation = operation
	if detail != "" {
		m.view.Logs = appendLimited(m.view.Logs, detail, 200)
	}
	m.mu.Unlock()
	m.signal()
}

func (m *Manager) captureOutput(output string) {
	lines := tailLines(output, 80)
	if len(lines) == 0 {
		return
	}
	m.mu.Lock()
	for _, line := range lines {
		m.view.Logs = appendLimited(m.view.Logs, line, 200)
	}
	m.mu.Unlock()
	m.signal()
}

func (m *Manager) addLog(line string) {
	m.mu.Lock()
	m.view.Logs = appendLimited(m.view.Logs, time.Now().Format("15:04:05")+"  "+line, 200)
	m.mu.Unlock()
	m.signal()
}

func (m *Manager) save() error {
	m.saveMu.Lock()
	defer m.saveMu.Unlock()
	m.mu.Lock()
	state := m.saved
	m.mu.Unlock()
	if err := os.MkdirAll(m.dataDir, 0700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(m.dataDir, "manager-*.json.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err = tmp.Write(raw); err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmpPath, m.statePath)
}

func (m *Manager) signal() {
	if m.changed != nil {
		m.changed()
	}
}
