package ayakaleaf

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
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
}

func New(dataDir string, changed func()) *Manager {
	dir := filepath.Join(dataDir, "integrations", "ayakaleaf-pro")
	m := &Manager{
		dataDir:   dir,
		statePath: filepath.Join(dir, "manager.json"),
		changed:   changed,
		client: &http.Client{
			Timeout:       20 * time.Second,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
		},
		view: View{Port: defaultPort, Status: "尚未检查运行环境", Backups: []Backup{}, Logs: []string{}, LANURLs: []string{}},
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
		m.view.Error = "点击安装后，Ayakaleaf 数据、镜像和缓存会保存在 GeneralStore 安装目录"
		m.mu.Unlock()
		m.signal()
		return nil
	}
	m.mu.Lock()
	m.view.DistroInstalled = true
	m.view.Distro = appDistroName
	m.mu.Unlock()
	m.mu.Lock()
	m.saved.Distro = distro
	m.view.Distro = distro
	m.mu.Unlock()
	_ = m.save()

	probe, err := m.runWSLTimeout(ctx, distro, probeScript(), 15*time.Second)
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
	m.signal()
	return nil
}

func (m *Manager) CheckUpdates(ctx context.Context) error {
	return m.launch(ctx, "正在查询 Ayakaleaf Pro 发布", func(ctx context.Context) error {
		r, err := m.latestRelease(ctx)
		if err != nil {
			return err
		}
		m.mu.Lock()
		m.view.LatestVersion = r.Version
		m.view.ReleaseURL = r.Release.HTMLURL
		m.view.ReleaseNotes = r.Release.Body
		m.view.PublishedAt = r.Release.PublishedAt.UTC().Format(time.RFC3339)
		m.view.LastChecked = time.Now().Unix()
		m.view.UpdateAvailable = isNewer(r.Version, m.view.CurrentVersion)
		m.view.Status = "已完成 Ayakaleaf Pro 独立更新检查"
		m.mu.Unlock()
		m.addLog("已检查上游 Ayakaleaf Pro 发布：v" + r.Version)
		return nil
	})
}

func (m *Manager) Install(ctx context.Context) error {
	return m.launch(ctx, "正在初始化 Ayakaleaf Pro", func(ctx context.Context) error {
		m.mu.Lock()
		port, lan := m.saved.Port, m.saved.LAN
		m.mu.Unlock()
		distro, err := ensureAppDistro(ctx, m.dataDir, func(stage string) {
			m.setOperation(stage, "独立 WSL、Docker 镜像和应用缓存将保存在安装目录")
		})
		if err != nil {
			return err
		}
		m.mu.Lock()
		m.saved.Distro = distro
		m.view.Distro = distro
		m.view.DistroInstalled = true
		m.view.DockerInstalled = true
		m.view.EnvironmentReady = true
		m.view.DockerReady = true
		m.mu.Unlock()
		_ = m.save()
		release, err := m.latestRelease(ctx)
		if err != nil {
			return fmt.Errorf("无法确认上游最新版本：%w", err)
		}
		m.setOperation("正在下载官方 Toolkit", "下载部署脚本")
		out, err := m.runWSLTimeout(ctx, distro, installScript(release.Version, port, lan), 90*time.Minute)
		m.captureOutput(out)
		if err != nil {
			return err
		}
		m.setOperation("正在下载服务镜像并启动", "下载服务器、数据库和 Git Bridge 镜像；TeX Live 编译镜像可在服务启动后按需下载")
		out, err = m.runStartScript(ctx, distro, 90*time.Minute)
		m.captureOutput(out)
		if err != nil {
			return err
		}
		m.setOperation("等待服务就绪", "正在等待 Ayakaleaf Pro Web 服务响应")
		if err = m.waitForReady(ctx, port, 15*time.Minute); err != nil {
			return fmt.Errorf("容器已启动，但 Web 服务尚未就绪：%w", err)
		}
		m.addLog("Ayakaleaf Pro v" + release.Version + " 已启动")
		return nil
	})
}

func (m *Manager) StartService(ctx context.Context) error {
	return m.launch(ctx, "正在启动 Ayakaleaf Pro", func(ctx context.Context) error {
		m.mu.Lock()
		installed, distro, port := m.view.Installed, m.view.Distro, m.saved.Port
		m.mu.Unlock()
		if !installed {
			return errors.New("尚未安装 Ayakaleaf Pro")
		}
		out, err := m.runStartScript(ctx, distro, 45*time.Minute)
		m.captureOutput(out)
		if err != nil {
			return err
		}
		return m.waitForReady(ctx, port, 10*time.Minute)
	})
}

func (m *Manager) runStartScript(ctx context.Context, distro string, timeout time.Duration) (string, error) {
	if err := m.ensureDistroKeepAlive(ctx, distro); err != nil {
		return "", err
	}
	return m.runWSLTimeout(ctx, distro, startScript(), timeout)
}

func (m *Manager) ensureDistroKeepAlive(ctx context.Context, distro string) error {
	if !strings.EqualFold(distro, appDistroName) {
		return errors.New("Ayakaleaf 保持进程仅允许用于 GeneralStore-Ayakaleaf")
	}
	m.keepAliveMu.Lock()
	defer m.keepAliveMu.Unlock()
	if m.keepAlive != nil {
		select {
		case <-m.keepAlive.done:
			m.keepAlive = nil
		default:
			return nil
		}
	}
	keepAlive, err := startDistroKeepAlive(ctx, distro)
	if err != nil {
		return err
	}
	m.keepAlive = keepAlive
	return nil
}

func (m *Manager) stopOwnedDistroRuntime(ctx context.Context, distro string) error {
	if !strings.EqualFold(distro, appDistroName) {
		return errors.New("Ayakaleaf 停止操作仅允许用于 GeneralStore-Ayakaleaf")
	}
	if err := terminateDistroRuntime(ctx, distro); err != nil {
		return err
	}
	m.clearDistroKeepAlive()
	return nil
}

func (m *Manager) clearDistroKeepAlive() {
	m.keepAliveMu.Lock()
	m.keepAlive = nil
	m.keepAliveMu.Unlock()
}

func (m *Manager) InstallDocker(ctx context.Context) error {
	return m.launchWithDetail(ctx, "正在安装独立 Docker", "只在 GeneralStore-Ayakaleaf 中安装 Docker Engine 和 Compose", func(ctx context.Context) error {
		present, err := appDistroPresent(ctx, m.dataDir)
		if err != nil {
			return err
		}
		if !present {
			return errors.New("没有找到经过校验的 GeneralStore-Ayakaleaf 环境")
		}
		workCtx, cancel := context.WithTimeout(ctx, 45*time.Minute)
		defer cancel()
		if err := provisionDocker(workCtx, appDistroName); err != nil {
			return err
		}
		m.addLog("已在 GeneralStore-Ayakaleaf 中安装 Docker Engine 和 Compose")
		return nil
	})
}

func (m *Manager) UninstallDocker(ctx context.Context) error {
	return m.launchWithDetail(ctx, "正在卸载独立 Docker", "只移除 GeneralStore-Ayakaleaf 内的 Docker、容器和镜像；Ayakaleaf 项目、配置与备份保留", func(ctx context.Context) error {
		present, err := appDistroPresent(ctx, m.dataDir)
		if err != nil {
			return err
		}
		if !present {
			return errors.New("没有找到经过校验的 GeneralStore-Ayakaleaf 环境")
		}
		out, err := m.runWSLTimeout(ctx, appDistroName, uninstallDockerScript(), 20*time.Minute)
		m.captureOutput(out)
		if err == nil {
			err = m.stopOwnedDistroRuntime(ctx, appDistroName)
		}
		return err
	})
}

func (m *Manager) UninstallWSL(ctx context.Context) error {
	return m.uninstallOwnedWSL(ctx, false)
}

func (m *Manager) UninstallComplete(ctx context.Context) error {
	return m.uninstallOwnedWSL(ctx, true)
}

func (m *Manager) uninstallOwnedWSL(ctx context.Context, removeManagerData bool) error {
	operation := "正在卸载 Ayakaleaf 独立 WSL"
	detail := "仅注销并删除 GeneralStore-Ayakaleaf，不更改 Windows WSL 功能或其他发行版"
	if removeManagerData {
		operation = "正在完全卸载 Ayakaleaf Pro"
		detail = "先保留论文项目数据，再注销面板专属 Ubuntu 并清理 Docker、镜像、缓存和面板管理文件"
	}
	return m.launchWithDetail(ctx, operation, detail, func(ctx context.Context) error {
		preservedProjects := ""
		if removeManagerData {
			var err error
			preservedProjects, err = m.exportAyakaleafProjects(ctx)
			if err != nil {
				return fmt.Errorf("论文项目数据导出失败，尚未继续卸载：%w", err)
			}
		}
		// Stop the keep-alive handle before unregistering, otherwise WSL may keep
		// the distro busy and leave its virtual disk behind.
		m.clearDistroKeepAlive()
		if err := uninstallOwnedDistro(ctx, m.dataDir, removeManagerData); err != nil {
			return err
		}
		if preservedProjects != "" {
			m.addLog("论文项目数据已导出并保留：" + preservedProjects)
		} else if removeManagerData {
			m.addLog("没有发现可保留的论文项目数据")
		}
		if removeManagerData {
			m.addLog("已注销 GeneralStore-Ayakaleaf，并清理 Ayakaleaf 管理目录")
		} else {
			m.addLog("已移除 GeneralStore-Ayakaleaf 独立环境")
		}
		return nil
	})
}

func (m *Manager) StopService(ctx context.Context) error {
	return m.launch(ctx, "正在停止 Ayakaleaf Pro", func(ctx context.Context) error {
		m.mu.Lock()
		installed, distro := m.view.Installed, m.view.Distro
		m.mu.Unlock()
		if !installed {
			return errors.New("尚未安装 Ayakaleaf Pro")
		}
		out, err := m.runWSLTimeout(ctx, distro, stopScript(), 3*time.Minute)
		m.captureOutput(out)
		if err == nil {
			err = m.stopOwnedDistroRuntime(ctx, distro)
		}
		return err
	})
}

func (m *Manager) SetLAN(ctx context.Context, enabled bool) error {
	return m.launchWithDetail(ctx, "正在应用局域网访问设置", "", func(ctx context.Context) error {
		m.mu.Lock()
		distro, installed, wasRunning, port := m.view.Distro, m.view.Installed, m.view.Running, m.saved.Port
		m.mu.Unlock()
		if !installed {
			return errors.New("请先安装 Ayakaleaf Pro")
		}
		listen := "127.0.0.1"
		if enabled {
			listen = "0.0.0.0"
		}
		out, err := m.runWSLTimeout(ctx, distro, setLANScript(listen), 2*time.Minute)
		m.captureOutput(out)
		if err != nil {
			return err
		}
		if !wasRunning {
			m.addLog("局域网访问设置已保存；服务启动时生效")
			return nil
		}
		out, err = m.runStartScript(ctx, distro, 30*time.Minute)
		m.captureOutput(out)
		if err != nil {
			return err
		}
		if err = m.waitForReady(ctx, port, 10*time.Minute); err != nil {
			return fmt.Errorf("网络访问设置已保存，但服务重启后尚未就绪：%w", err)
		}
		if enabled {
			m.addLog(fmt.Sprintf("已启用局域网监听，端口 %d；若其他设备连接失败，请允许 Windows 防火墙的此 TCP 端口", port))
		}
		return nil
	})
}

func (m *Manager) Update(ctx context.Context) error {
	return m.launch(ctx, "正在更新 Ayakaleaf Pro", func(ctx context.Context) error {
		m.mu.Lock()
		distro, installed := m.view.Distro, m.view.Installed
		current := m.view.CurrentVersion
		latest := m.view.LatestVersion
		port := m.saved.Port
		m.mu.Unlock()
		if !installed {
			return errors.New("尚未安装 Ayakaleaf Pro")
		}
		r, err := m.latestRelease(ctx)
		if err != nil {
			return err
		}
		latest = r.Version
		m.mu.Lock()
		m.view.LatestVersion = latest
		m.view.ReleaseURL = r.Release.HTMLURL
		m.view.ReleaseNotes = r.Release.Body
		m.view.PublishedAt = r.Release.PublishedAt.UTC().Format(time.RFC3339)
		m.view.LastChecked = time.Now().Unix()
		m.view.UpdateAvailable = isNewer(latest, current)
		m.mu.Unlock()
		if !versionPattern.MatchString(latest) {
			return errors.New("上游返回的版本号格式无效")
		}
		if !versionPattern.MatchString(current) {
			return errors.New("已安装版本号无效，无法安全执行升级")
		}
		if !isNewer(latest, current) {
			return errors.New("当前已经是上游最新版本")
		}
		m.setOperation("正在下载 Ayakaleaf Pro 镜像", "服务保持运行，先准备更新镜像")
		out, err := m.runWSLTimeout(ctx, distro, pullScript(latest), 90*time.Minute)
		m.captureOutput(out)
		if err != nil {
			return err
		}
		m.setOperation("正在停止服务并备份数据", "项目文件、MongoDB、Redis、设置和密钥配置都会写入备份")
		out, err = m.runWSLTimeout(ctx, distro, stopScript(), 3*time.Minute)
		m.captureOutput(out)
		if err != nil {
			return err
		}
		backupID := backupID("preupdate")
		out, err = m.runWSLTimeout(ctx, distro, backupStoppedScript(backupID), 30*time.Minute)
		m.captureOutput(out)
		if err != nil {
			restartOut, restartErr := m.runStartScript(context.Background(), distro, 45*time.Minute)
			m.captureOutput(restartOut)
			if restartErr != nil {
				return fmt.Errorf("更新前备份失败，原服务也未能重新启动：备份错误：%v；启动错误：%w", err, restartErr)
			}
			return fmt.Errorf("更新前备份失败，已尝试重新启动原服务：%w", err)
		}
		m.setOperation("正在切换 Ayakaleaf Pro 版本", "保留部署 Toolkit 版本不变")
		out, err = m.runWSLTimeout(ctx, distro, setVersionScript(latest), 2*time.Minute)
		m.captureOutput(out)
		if err == nil {
			out, err = m.runStartScript(ctx, distro, 45*time.Minute)
			m.captureOutput(out)
		}
		if err == nil {
			err = m.waitForReady(ctx, port, 15*time.Minute)
		}
		if err != nil {
			m.setOperation("正在恢复旧镜像版本", "已保留更新前备份；若新版已执行数据库迁移，恢复备份可回到更新前数据")
			_, revertErr := m.runWSLTimeout(context.Background(), distro, setVersionScript(current), 2*time.Minute)
			startOut, startErr := m.runStartScript(context.Background(), distro, 45*time.Minute)
			m.captureOutput(startOut)
			if revertErr == nil && startErr == nil {
				startErr = m.waitForReady(context.Background(), port, 10*time.Minute)
			}
			if revertErr != nil || startErr != nil {
				return fmt.Errorf("更新后服务未就绪；备份 %s 已保留，旧版本自动恢复未完成（恢复错误：%v；启动错误：%v）：%w", backupID, revertErr, startErr, err)
			}
			return fmt.Errorf("新版服务未就绪，已切回 v%s；更新前备份为 %s，若数据库迁移已执行请从该备份恢复：%w", current, backupID, err)
		}
		m.addLog(fmt.Sprintf("Ayakaleaf Pro 已更新：v%s → v%s；备份 %s", current, latest, backupID))
		return nil
	})
}

func (m *Manager) CreateBackup(ctx context.Context) error {
	return m.launchWithDetail(ctx, "正在创建 Ayakaleaf Pro 备份", "", func(ctx context.Context) error {
		m.mu.Lock()
		distro, installed := m.view.Distro, m.view.Installed
		wasRunning := m.view.Running
		m.mu.Unlock()
		if !installed {
			return errors.New("尚未安装 Ayakaleaf Pro")
		}
		if wasRunning {
			m.setOperation("正在停止服务", "为创建一致性备份，数据库服务会短暂停止")
		}
		sout, stopErr := m.runWSLTimeout(ctx, distro, stopScript(), 3*time.Minute)
		m.captureOutput(sout)
		if stopErr != nil {
			return stopErr
		}
		id := backupID("manual")
		out, err := m.runWSLTimeout(ctx, distro, backupStoppedScript(id), 30*time.Minute)
		m.captureOutput(out)
		if wasRunning {
			startOut, startErr := m.runStartScript(context.Background(), distro, 30*time.Minute)
			m.captureOutput(startOut)
			if err != nil && startErr != nil {
				return fmt.Errorf("创建备份和重新启动服务均失败：备份错误：%v；启动错误：%w", err, startErr)
			}
			if err == nil {
				err = startErr
			}
		}
		if err == nil {
			m.addLog("已创建备份 " + id)
		}
		return err
	})
}

func (m *Manager) Restore(ctx context.Context, id string) error {
	if !backupPattern.MatchString(id) {
		return errors.New("备份编号无效")
	}
	return m.launchWithDetail(ctx, "正在恢复 Ayakaleaf Pro 备份", "", func(ctx context.Context) error {
		m.mu.Lock()
		distro, installed, wasRunning, port := m.view.Distro, m.view.Installed, m.view.Running, m.saved.Port
		m.mu.Unlock()
		if !installed {
			return errors.New("尚未安装 Ayakaleaf Pro")
		}
		out, err := m.runWSLTimeout(ctx, distro, stopScript(), 3*time.Minute)
		m.captureOutput(out)
		if err != nil {
			return err
		}
		beforeID := backupID("before-restore")
		out, err = m.runWSLTimeout(ctx, distro, backupStoppedScript(beforeID), 30*time.Minute)
		m.captureOutput(out)
		if err != nil {
			if wasRunning {
				restartOut, restartErr := m.runStartScript(context.Background(), distro, 45*time.Minute)
				m.captureOutput(restartOut)
				if restartErr != nil {
					return fmt.Errorf("恢复前安全备份失败，原服务也未能重新启动：备份错误：%v；启动错误：%w", err, restartErr)
				}
				return fmt.Errorf("恢复前安全备份失败，已尝试重新启动原服务：%w", err)
			}
			return fmt.Errorf("恢复前安全备份失败，服务仍保持停止：%w", err)
		}
		out, err = m.runWSLTimeout(ctx, distro, restoreScript(id), 30*time.Minute)
		m.captureOutput(out)
		if err != nil {
			_, rollbackErr := m.runWSLTimeout(context.Background(), distro, restoreScript(beforeID), 30*time.Minute)
			if rollbackErr == nil && wasRunning {
				_, rollbackErr = m.runStartScript(context.Background(), distro, 45*time.Minute)
			}
			if rollbackErr != nil {
				return fmt.Errorf("恢复失败，且回到原状态未完成；安全备份 %s 已保留：%w", beforeID, err)
			}
			return fmt.Errorf("恢复失败，已回到原状态；安全备份 %s 仍保留：%w", beforeID, err)
		}
		if wasRunning {
			out, err = m.runStartScript(ctx, distro, 45*time.Minute)
			m.captureOutput(out)
			if err != nil {
				return fmt.Errorf("数据已还原，但服务启动失败；恢复前备份 %s 已保留：%w", beforeID, err)
			}
			if err = m.waitForReady(ctx, port, 15*time.Minute); err != nil {
				return fmt.Errorf("数据已还原，但 Web 服务尚未就绪；恢复前备份 %s 已保留：%w", beforeID, err)
			}
		}
		m.addLog(fmt.Sprintf("已恢复备份 %s；恢复前状态备份为 %s", id, beforeID))
		return nil
	})
}

func (m *Manager) CleanCache(ctx context.Context) error {
	return m.launchWithDetail(ctx, "正在清理 Ayakaleaf 构建缓存", "只清理 GeneralStore 独立运行环境中的构建缓存", func(ctx context.Context) error {
		m.mu.Lock()
		distro, installed := m.view.Distro, m.view.Installed
		m.mu.Unlock()
		if !installed {
			return errors.New("请先初始化 Ayakaleaf Pro 环境")
		}
		out, err := m.runWSLTimeout(ctx, distro, cleanCacheScript(), 10*time.Minute)
		m.captureOutput(out)
		return err
	})
}

func (m *Manager) ClearDependencies(ctx context.Context) error {
	return m.launchWithDetail(ctx, "正在清空 Ayakaleaf Toolkit 依赖", "停止 Ayakaleaf 容器；保留项目数据、配置和备份", func(ctx context.Context) error {
		m.mu.Lock()
		distro, toolkitReady := m.view.Distro, m.view.ToolkitReady
		m.mu.Unlock()
		if !toolkitReady {
			return errors.New("未发现可清理的 Ayakaleaf Toolkit")
		}
		out, err := m.runWSLTimeout(ctx, distro, clearDependenciesScript(), 10*time.Minute)
		m.captureOutput(out)
		if err == nil {
			err = m.stopOwnedDistroRuntime(ctx, distro)
		}
		return err
	})
}

func (m *Manager) ClearImages(ctx context.Context) error {
	return m.launchWithDetail(ctx, "正在清空 Ayakaleaf 镜像", "停止 Ayakaleaf 容器后移除 Ayakaleaf Pro、Git Bridge 和 TeX Live 镜像；保留 MongoDB、Redis 镜像与数据卷", func(ctx context.Context) error {
		m.mu.Lock()
		distro, installed := m.view.Distro, m.view.Installed
		m.mu.Unlock()
		if !installed {
			return errors.New("请先初始化 Ayakaleaf Pro 环境")
		}
		out, err := m.runWSLTimeout(ctx, distro, clearImagesScript(), 20*time.Minute)
		m.captureOutput(out)
		if err == nil {
			err = m.stopOwnedDistroRuntime(ctx, distro)
		}
		return err
	})
}

func (m *Manager) PullCompileImages(ctx context.Context) error {
	return m.launchWithDetail(ctx, "正在下载 TeX Live 编译镜像", "启动论文服务并下载 Toolkit 配置的 TeX Live 镜像；首次下载可能较大", func(ctx context.Context) error {
		m.mu.Lock()
		distro, installed := m.view.Distro, m.view.Installed
		m.mu.Unlock()
		if !installed {
			return errors.New("请先初始化 Ayakaleaf Pro")
		}
		if err := m.ensureDistroKeepAlive(ctx, distro); err != nil {
			return err
		}
		out, err := m.runWSLTimeout(ctx, distro, pullCompileImagesScript(), 90*time.Minute)
		m.captureOutput(out)
		return err
	})
}

func (m *Manager) LoadLogs(ctx context.Context) error {
	return m.launchWithDetail(ctx, "正在读取 Ayakaleaf Pro 日志", "", func(ctx context.Context) error {
		m.mu.Lock()
		distro, installed := m.view.Distro, m.view.Installed
		m.mu.Unlock()
		if !installed {
			return errors.New("尚未安装 Ayakaleaf Pro")
		}
		out, err := m.runWSLTimeout(ctx, distro, logsScript(), 2*time.Minute)
		m.mu.Lock()
		m.view.Logs = tailLines(out, 200)
		m.mu.Unlock()
		m.signal()
		return err
	})
}

func (m *Manager) launch(ctx context.Context, operation string, work func(context.Context) error) error {
	return m.launchWithDetail(ctx, operation, "", work)
}

func (m *Manager) launchWithDetail(ctx context.Context, operation, detail string, work func(context.Context) error) error {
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
		m.mu.Lock()
		m.view.Busy = false
		m.view.Operation = ""
		if err != nil {
			m.view.Error = err.Error()
			m.view.Status = "操作未完成"
			m.view.Logs = appendLimited(m.view.Logs, err.Error(), 200)
		} else {
			m.view.Error = ""
			m.view.Status = "操作完成"
		}
		m.mu.Unlock()
		m.signal()
		_ = m.Refresh(context.Background())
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
	tmp := m.statePath + ".tmp"
	if err = os.WriteFile(tmp, raw, 0600); err != nil {
		return err
	}
	if err = os.WriteFile(m.statePath, raw, 0600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	_ = os.Remove(tmp)
	return nil
}

func (m *Manager) signal() {
	if m.changed != nil {
		m.changed()
	}
}

func (m *Manager) latestRelease(ctx context.Context) (struct {
	Version string
	Release release
}, error) {
	var result struct {
		Version string
		Release release
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ReleaseAPI, nil)
	if err != nil {
		return result, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "LanProjectSync-Ayakaleaf-Manager")
	resp, err := m.client.Do(req)
	if err != nil {
		return result, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return result, fmt.Errorf("GitHub Releases 返回 HTTP %d", resp.StatusCode)
	}
	var r release
	if err = json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&r); err != nil {
		return result, fmt.Errorf("读取 Ayakaleaf Pro 发布信息失败：%w", err)
	}
	version := strings.TrimPrefix(r.TagName, "pro-v")
	if !versionPattern.MatchString(version) || r.Draft || r.Prerelease {
		return result, fmt.Errorf("上游最新发布标签格式不支持：%s", r.TagName)
	}
	parsedURL, parseErr := url.ParseRequestURI(r.HTMLURL)
	if parseErr != nil || parsedURL.Scheme != "https" || parsedURL.Host != "github.com" {
		return result, errors.New("上游发布链接无效")
	}
	result.Version = version
	result.Release = r
	return result, nil
}

func (m *Manager) urlReady(port int) bool {
	if port < 1 || port > 65535 {
		return false
	}
	client := &http.Client{Timeout: 1500 * time.Millisecond, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/login", port))
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 400
}

func (m *Manager) waitForReady(ctx context.Context, port int, timeout time.Duration) error {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		if m.urlReady(port) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return errors.New("等待超时")
		case <-ticker.C:
		}
	}
}

func (m *Manager) localURLs(port int) []string {
	out := []string{}
	interfaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addresses {
			ipnet, ok := addr.(*net.IPNet)
			if !ok || ipnet.IP.To4() == nil || ipnet.IP.IsLoopback() || ipnet.IP.IsLinkLocalUnicast() {
				continue
			}
			out = append(out, fmt.Sprintf("http://%s:%d/", ipnet.IP.To4().String(), port))
		}
	}
	sort.Strings(out)
	return out
}

func choosePort(preferred int) int {
	for port := preferred; port < preferred+128 && port <= 65535; port++ {
		listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			continue
		}
		_ = listener.Close()
		return port
	}
	return preferred
}

func parseFields(raw string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		key, value, ok := strings.Cut(line, "=")
		if ok {
			out[key] = value
		}
	}
	return out
}

func parsePort(raw string, fallback int) int {
	port, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || port < 1 || port > 65535 {
		return fallback
	}
	return port
}

func parseBackups(raw string) []Backup {
	out := []Backup{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		id := strings.TrimPrefix(line, "backup=")
		if backupPattern.MatchString(id) {
			out = append(out, Backup{ID: id})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out
}

func appendLimited(lines []string, line string, limit int) []string {
	lines = append(lines, line)
	if len(lines) > limit {
		lines = append([]string(nil), lines[len(lines)-limit:]...)
	}
	return lines
}

func tailLines(raw string, limit int) []string {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return nil
	}
	if len(lines) > limit {
		lines = lines[len(lines)-limit:]
	}
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimRight(line, "\r")
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

func isNewer(candidate, current string) bool {
	if !versionPattern.MatchString(candidate) || !versionPattern.MatchString(current) {
		return false
	}
	a, b := strings.Split(candidate, "."), strings.Split(current, ".")
	for i := 0; i < 3; i++ {
		av, _ := strconv.Atoi(a[i])
		bv, _ := strconv.Atoi(b[i])
		if av != bv {
			return av > bv
		}
	}
	return false
}

func backupID(kind string) string {
	return "ayakaleaf-" + time.Now().Format("20060102-150405") + "-" + kind + ".tar.gz"
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func friendlyWSLError(err error) string {
	text := err.Error()
	if strings.Contains(strings.ToLower(text), "access denied") || strings.Contains(text, "E_ACCESSDENIED") {
		return "Windows 当前环境无法访问 WSL2，请在桌面会话中运行杂货铺并确认已安装 WSL2"
	}
	return text
}

func probeScript() string {
	return `set +e
BASE="$GENERALSTORE_AYAKALEAF_BASE"
ROOT="$GENERALSTORE_AYAKALEAF_TOOLKIT"
command -v git >/dev/null 2>&1 && echo git=1 || echo git=0
command -v docker >/dev/null 2>&1 && echo docker_installed=1 || echo docker_installed=0
docker compose version >/dev/null 2>&1 && echo compose=1 || echo compose=0
docker info >/dev/null 2>&1 && echo daemon=1 || echo daemon=0
[ -d "$ROOT/.git" ] && echo toolkit=1 || echo toolkit=0
[ -f "$ROOT/config/version" ] && echo installed=1 || echo installed=0
if [ -f "$ROOT/config/version" ]; then printf 'version='; tr -d '\r\n' < "$ROOT/config/version"; printf '\n'; fi
if [ -f "$ROOT/config/overleaf.rc" ]; then
  sed -n 's/^OVERLEAF_PORT=//p' "$ROOT/config/overleaf.rc" | head -n1 | sed 's/^/port=/'
  sed -n 's/^OVERLEAF_LISTEN_IP=//p' "$ROOT/config/overleaf.rc" | head -n1 | grep -q '^0\.0\.0\.0$' && echo lan=1 || echo lan=0
fi
if [ -f "$ROOT/bin/docker-compose" ] && docker info >/dev/null 2>&1; then
  cd "$ROOT" && running=$(bash ./bin/docker-compose ps -q 2>/dev/null | wc -l | tr -d ' ')
  [ "${running:-0}" -gt 0 ] && echo running=1 || echo running=0
else echo running=0; fi
if [ -d "$BASE/backups" ]; then find "$BASE/backups" -maxdepth 1 -type f -name 'ayakaleaf-*.tar.gz' -printf 'backup=%f\n' 2>/dev/null; fi`
}

func installScript(version string, port int, lan bool) string {
	listen := "127.0.0.1"
	if lan {
		listen = "0.0.0.0"
	}
	return `set -euo pipefail
BASE="$GENERALSTORE_AYAKALEAF_BASE"
ROOT="$BASE/toolkit"
RETAINED="$BASE/retained"
STAGE=""
[ ! -L "$BASE" ] || { echo 'Ayakaleaf data directory is a symlink; refusing to continue.' >&2; exit 1; }
mkdir -p "$BASE"
if [ -L "$ROOT" ]; then echo 'Toolkit directory is a symlink; refusing to continue.' >&2; exit 1; fi
if [ -d "$ROOT/.git" ]; then
  TOOLKIT="$ROOT"
elif [ -e "$ROOT" ]; then
  echo 'Toolkit directory already exists but is not a Git checkout; refusing to overwrite it.' >&2
  exit 1
else
  STAGE=$(mktemp -d "$BASE/.toolkit-install.XXXXXX")
  trap 'if [ -n "${STAGE:-}" ] && [ -d "$STAGE" ]; then rm -rf -- "$STAGE"; fi' EXIT
  git clone --depth 1 ` + shellQuote(ToolkitURL) + ` "$STAGE"
  TOOLKIT="$STAGE"
fi
if [ -L "$RETAINED" ] || [ -L "$RETAINED/data" ] || [ -L "$RETAINED/config" ]; then
  echo 'Retained Ayakaleaf data contains a symlink; refusing to continue.' >&2
  exit 1
fi
for name in data config; do
  if [ -e "$RETAINED/$name" ] && [ ! -d "$RETAINED/$name" ]; then echo "Retained $name path is not a directory; refusing to continue." >&2; exit 1; fi
done
if [ -d "$RETAINED/data" ]; then
  if [ "$TOOLKIT" = "$ROOT" ] || [ -L "$TOOLKIT/data" ]; then echo 'Both retained and Toolkit data exist; refusing to merge them.' >&2; exit 1; fi
  rm -rf -- "$TOOLKIT/data"
  cp -a "$RETAINED/data" "$TOOLKIT/data"
fi
if [ -d "$RETAINED/config" ]; then
  if [ "$TOOLKIT" = "$ROOT" ]; then echo 'Retained configuration cannot be restored into an existing Toolkit checkout.' >&2; exit 1; fi
  [ ! -L "$TOOLKIT/config" ] || { echo 'Toolkit config directory is a symlink; refusing to continue.' >&2; exit 1; }
  rm -rf -- "$TOOLKIT/config"
  mkdir -p "$TOOLKIT/config"
  cp -a "$RETAINED/config/." "$TOOLKIT/config/"
fi
cd "$TOOLKIT"
if [ ! -f config/version ] && [ ! -f config/overleaf.rc ] && [ ! -f config/variables.env ]; then
  bash ./bin/init
elif [ ! -f config/version ] || [ ! -f config/overleaf.rc ] || [ ! -f config/variables.env ]; then
  echo 'Toolkit configuration is incomplete; refusing to overwrite it.' >&2
  exit 1
fi
set_kv() {
  file="$1"; key="$2"; value="$3"
  if grep -q "^${key}=" "$file"; then awk -v key="$key" '$0 !~ "^" key "=" { print }' "$file" > "$file.tmp" && mv "$file.tmp" "$file"; fi
  printf -v escaped '%q' "$value"
  printf '%s=%s\n' "$key" "$escaped" >> "$file"
}
set_kv config/overleaf.rc SERVER_PRO true
set_kv config/overleaf.rc OVERLEAF_LISTEN_IP ` + shellQuote(listen) + `
set_kv config/overleaf.rc OVERLEAF_PORT ` + strconv.Itoa(port) + `
set_kv config/overleaf.rc GIT_BRIDGE_ENABLED true
set_kv config/overleaf.rc SIBLING_CONTAINERS_ENABLED true
mkdir -p "$BASE/persistent/overleaf" "$BASE/persistent/mongo" "$BASE/persistent/redis" "$BASE/persistent/git-bridge"
set_kv config/overleaf.rc OVERLEAF_DATA_PATH "$BASE/persistent/overleaf"
set_kv config/overleaf.rc MONGO_DATA_PATH "$BASE/persistent/mongo"
set_kv config/overleaf.rc REDIS_DATA_PATH "$BASE/persistent/redis"
set_kv config/overleaf.rc GIT_BRIDGE_DATA_PATH "$BASE/persistent/git-bridge"
mkdir -p "$BASE/persistent/logs"
set_kv config/overleaf.rc OVERLEAF_LOG_PATH "$BASE/persistent/logs"
images=$(sed -n 's/^# ALL_TEX_LIVE_DOCKER_IMAGES=//p' lib/config-seed/variables.env | head -n1 | tr -d '"' | tr -d '\r')
if [ -z "$images" ]; then echo 'Toolkit seed does not define sandbox TeX Live images.' >&2; exit 1; fi
image_names=$(printf '%s\n' "$images" | sed -E 's|ghcr\.io/ayaka-notes/texlive-full:([0-9]+)\.[0-9]+|TeX Live \1|g')
set_kv config/variables.env ALL_TEX_LIVE_DOCKER_IMAGES "$images"
set_kv config/variables.env ALL_TEX_LIVE_DOCKER_IMAGE_NAMES "$image_names"
first_image=${images%%,*}
set_kv config/variables.env TEX_LIVE_DOCKER_IMAGE "$first_image"
printf '%s\n' ` + shellQuote(version) + ` > config/version
mkdir -p "$BASE/backups"
if [ "$TOOLKIT" != "$ROOT" ]; then mv "$TOOLKIT" "$ROOT"; STAGE=""; fi
if [ -d "$RETAINED" ]; then
  rm -rf -- "$RETAINED/data" "$RETAINED/config"
  rmdir "$RETAINED" 2>/dev/null || true
fi
`
}

func cleanCacheScript() string {
	return `set -euo pipefail
systemctl enable --now docker.service docker.socket
docker info >/dev/null
docker builder prune --all --force --filter 'until=24h'`
}

func uninstallDockerScript() string {
	return `set -euo pipefail
ROOT="$GENERALSTORE_AYAKALEAF_TOOLKIT"
for path in /var/lib/docker /var/lib/containerd /etc/docker; do
  [ ! -L "$path" ] || { echo "Docker data path is a symlink; refusing to remove it: $path" >&2; exit 1; }
done
if command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1 && [ -f "$ROOT/bin/docker-compose" ]; then
  (cd "$ROOT" && bash ./bin/docker-compose down --remove-orphans)
fi
systemctl disable docker.socket docker.service containerd.service >/dev/null 2>&1 || true
systemctl stop docker.socket docker.service containerd.service >/dev/null 2>&1 || true
export DEBIAN_FRONTEND=noninteractive
apt-get purge -y docker.io docker-compose-v2 containerd runc
rm -rf -- /var/lib/docker /var/lib/containerd /etc/docker
rm -f -- /run/docker.sock
echo 'Docker Engine, Compose, containers, images, and Docker-managed volumes removed; Ayakaleaf project data, configuration, and backups were preserved.'`
}

func clearDependenciesScript() string {
	return `set -euo pipefail
BASE="$GENERALSTORE_AYAKALEAF_BASE"
ROOT="$GENERALSTORE_AYAKALEAF_TOOLKIT"
PERSISTENT="$BASE/toolkit"
RETAINED="$BASE/retained"
systemctl enable --now docker.service docker.socket
[ "$PERSISTENT" = "$BASE/toolkit" ] || { echo 'Unexpected Toolkit path.' >&2; exit 1; }
[ ! -L "$BASE" ] && [ ! -L "$ROOT" ] && [ ! -L "$RETAINED" ] || { echo 'A managed directory is a symlink; refusing to continue.' >&2; exit 1; }
[ -d "$PERSISTENT/.git" ] || { echo 'Ayakaleaf Toolkit checkout was not found.' >&2; exit 1; }
[ -f "$ROOT/bin/docker-compose" ] || { echo 'Toolkit Docker Compose command was not found; refusing to remove dependencies.' >&2; exit 1; }
docker info >/dev/null
for name in data config; do
  [ ! -L "$PERSISTENT/$name" ] || { echo "Toolkit $name directory is a symlink; refusing to continue." >&2; exit 1; }
  if [ -e "$PERSISTENT/$name" ] && [ ! -d "$PERSISTENT/$name" ]; then echo "Toolkit $name path is not a directory; refusing to continue." >&2; exit 1; fi
  if [ -e "$RETAINED/$name" ] || [ -L "$RETAINED/$name" ]; then echo "Retained $name already exists; refusing to overwrite it." >&2; exit 1; fi
done
mkdir -p "$RETAINED"
(cd "$ROOT" && bash ./bin/docker-compose down --remove-orphans)
if [ -d "$PERSISTENT/data" ]; then mv "$PERSISTENT/data" "$RETAINED/data"; fi
if [ -d "$PERSISTENT/config" ]; then mv "$PERSISTENT/config" "$RETAINED/config"; fi
rm -rf -- "$PERSISTENT"
rmdir "$RETAINED" 2>/dev/null || true
echo 'Ayakaleaf Toolkit dependencies cleared; project data, configuration, and backups were preserved.'`
}

func clearImagesScript() string {
	stop := `if [ -e "$ROOT" ]; then
  [ ! -L "$ROOT" ] || { echo 'Toolkit directory is a symlink; refusing to continue.' >&2; exit 1; }
fi
if [ -d "$ROOT/.git" ] && [ -f "$ROOT/bin/docker-compose" ]; then
  (cd "$ROOT" && bash ./bin/docker-compose down --remove-orphans)
fi
`
	return `set -euo pipefail
set -f
BASE="$GENERALSTORE_AYAKALEAF_BASE"
ROOT="$GENERALSTORE_AYAKALEAF_TOOLKIT"
systemctl enable --now docker.service docker.socket
[ ! -L "$BASE" ] || { echo 'Ayakaleaf data directory is a symlink; refusing to continue.' >&2; exit 1; }
docker info >/dev/null
` + stop + `images=$(docker image ls --format '{{.Repository}}:{{.Tag}}' | while IFS= read -r ref; do
  repo=${ref%:*}
  case "$repo" in
    "` + ImageName + `"|"` + GitBridgeImage + `"|ayaka-notes/texlive-full|*/ayaka-notes/texlive-full) printf '%s\n' "$ref" ;;
    *)
      for file in "$ROOT/config/variables.env" "$BASE/retained/config/variables.env"; do
        [ -f "$file" ] || continue
        while IFS= read -r line; do
          line=${line%$'\r'}
          case "$line" in
            ALL_TEX_LIVE_DOCKER_IMAGES=*|TEX_LIVE_DOCKER_IMAGE=*)
              value=$(printf '%s' "${line#*=}" | tr -d '"' | tr -d "'")
              value=${value//,/ }
              for configured in $value; do
                if [ "$configured" = "$ref" ]; then printf '%s\n' "$ref"; break 3; fi
              done
              ;;
          esac
        done < "$file"
      done
      ;;
  esac
done)
if [ -z "$images" ]; then echo 'No Ayakaleaf Pro, Git Bridge, or configured Ayakaleaf TeX Live images were found.'; exit 0; fi
failed=0
while IFS= read -r image; do
  [ -n "$image" ] || continue
  if ! docker image rm "$image"; then failed=1; fi
done <<< "$images"
if [ "$failed" -ne 0 ]; then echo 'Some images remain because Docker could not safely remove them, for example because another container still uses them.' >&2; exit 1; fi
echo 'Ayakaleaf Pro, Git Bridge, and Ayakaleaf TeX Live images cleared; shared MongoDB and Redis images were preserved.'`
}

func startScript() string {
	return `set -euo pipefail
ROOT="$GENERALSTORE_AYAKALEAF_TOOLKIT"
systemctl enable --now docker.service docker.socket
cd "$ROOT"
SIBLING_CONTAINERS_PULL=false bash ./bin/up -d`
}

func pullCompileImagesScript() string {
	return `set -euo pipefail
ROOT="$GENERALSTORE_AYAKALEAF_TOOLKIT"
systemctl enable --now docker.service docker.socket
cd "$ROOT"
SIBLING_CONTAINERS_PULL=true bash ./bin/up -d`
}

func stopScript() string {
	return `set -euo pipefail
ROOT="$GENERALSTORE_AYAKALEAF_TOOLKIT"
systemctl enable --now docker.service docker.socket
cd "$ROOT"
bash ./bin/stop
systemctl disable --now docker.service docker.socket`
}

func setLANScript(listen string) string {
	return `set -euo pipefail
ROOT="$GENERALSTORE_AYAKALEAF_TOOLKIT"
cd "$ROOT"
file=config/overleaf.rc
key=OVERLEAF_LISTEN_IP
if grep -q "^${key}=" "$file"; then sed -i "s|^${key}=.*|${key}=` + listen + `|" "$file"; else printf '\n%s=%s\n' "$key" ` + listen + ` >> "$file"; fi`
}

func pullScript(version string) string {
	return `set -euo pipefail
systemctl enable --now docker.service docker.socket
docker pull ` + ImageName + `:` + version + `
docker pull ` + GitBridgeImage + `:` + version
}

func setVersionScript(version string) string {
	return `set -euo pipefail
ROOT="$GENERALSTORE_AYAKALEAF_TOOLKIT"
printf '%s\n' ` + shellQuote(version) + ` > "$ROOT/config/version"`
}

func backupStoppedScript(id string) string {
	if !backupPattern.MatchString(id) {
		return "false"
	}
	return `set -euo pipefail
BASE="$GENERALSTORE_AYAKALEAF_BASE"
ROOT="$BASE/toolkit"
mkdir -p "$BASE/backups"
tar -czf "$BASE/backups/` + id + `" -C "$ROOT" data config
printf '%s\n' ` + shellQuote(id)
}

func restoreScript(id string) string {
	if !backupPattern.MatchString(id) {
		return "false"
	}
	return `set -euo pipefail
BASE="$GENERALSTORE_AYAKALEAF_BASE"
ROOT="$BASE/toolkit"
ARCHIVE="$BASE/backups/` + id + `"
[ -f "$ARCHIVE" ]
tar -tzf "$ARCHIVE" | awk '($0 !~ /^(data|config)(\/|$)/ || $0 ~ /(^|\/)\.\.(\/|$)/) { bad=1 } END { exit bad }'
tar -tzf "$ARCHIVE" | grep -Eq '^data/?$'
tar -tzf "$ARCHIVE" | grep -Eq '^config/?$'
rm -rf "$ROOT/data" "$ROOT/config"
tar -xzf "$ARCHIVE" -C "$ROOT"
`
}

func logsScript() string {
	return `set -euo pipefail
ROOT="$GENERALSTORE_AYAKALEAF_TOOLKIT"
systemctl enable --now docker.service docker.socket
cd "$ROOT"
bash ./bin/docker-compose logs --tail=200`
}

func runWSLTimeout(ctx context.Context, distro, script string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return runWSL(ctx, distro, script)
}

func (m *Manager) runWSLTimeout(ctx context.Context, distro, script string, timeout time.Duration) (string, error) {
	if distro != "" && !strings.EqualFold(distro, appDistroName) {
		return "", errors.New("Ayakaleaf 操作被限制在 GeneralStore 独立 WSL 环境")
	}
	dataPath, err := filepath.Abs(m.dataDir)
	if err != nil {
		return "", err
	}
	bootstrap := `set -euo pipefail
WIN_DATA=` + shellQuote(dataPath) + `
WINDOWS_DATA="$(wslpath -a "$WIN_DATA")"
BASE="$HOME/.local/share/generalstore/ayakaleaf-pro"
[ -n "$WINDOWS_DATA" ] || { echo 'Cannot locate the previous Ayakaleaf data folder.' >&2; exit 1; }
[ ! -L "$WINDOWS_DATA" ] || { echo 'Previous Ayakaleaf data directory is a symlink; refusing migration.' >&2; exit 1; }
[ ! -L "$BASE" ] || { echo 'Ayakaleaf private data directory is a symlink; refusing to continue.' >&2; exit 1; }
mkdir -p "$BASE"
for name in toolkit backups persistent; do
  if [ -e "$WINDOWS_DATA/$name" ] && [ ! -e "$BASE/$name" ]; then cp -a -- "$WINDOWS_DATA/$name" "$BASE/$name"; fi
done
mkdir -p "$BASE/persistent/overleaf" "$BASE/persistent/mongo" "$BASE/persistent/redis" "$BASE/persistent/git-bridge" "$BASE/persistent/logs" "$BASE/backups"
export GENERALSTORE_AYAKALEAF_BASE="$BASE"
if [ -d "$BASE/toolkit/.git" ]; then
  [ ! -L "$BASE/toolkit" ] || { echo 'Toolkit directory is a symlink; refusing to continue.' >&2; exit 1; }
  if [ -f "$BASE/toolkit/config/overleaf.rc" ]; then
    set_kv() {
      file="$1"; key="$2"; value="$3"
      if grep -q "^${key}=" "$file"; then awk -v key="$key" '$0 !~ "^" key "=" { print }' "$file" > "$file.tmp" && mv "$file.tmp" "$file"; fi
      printf -v escaped '%q' "$value"
      printf '%s=%s\n' "$key" "$escaped" >> "$file"
    }
    set_kv "$BASE/toolkit/config/overleaf.rc" OVERLEAF_DATA_PATH "$BASE/persistent/overleaf"
    set_kv "$BASE/toolkit/config/overleaf.rc" MONGO_DATA_PATH "$BASE/persistent/mongo"
    set_kv "$BASE/toolkit/config/overleaf.rc" REDIS_DATA_PATH "$BASE/persistent/redis"
    set_kv "$BASE/toolkit/config/overleaf.rc" GIT_BRIDGE_DATA_PATH "$BASE/persistent/git-bridge"
    set_kv "$BASE/toolkit/config/overleaf.rc" OVERLEAF_LOG_PATH "$BASE/persistent/logs"
  fi
  RUNTIME="$(mktemp -d /tmp/generalstore-ayakaleaf.XXXXXX)"
  cp -a "$BASE/toolkit/." "$RUNTIME/"
  rm -rf -- "$RUNTIME/config" "$RUNTIME/data"
  mkdir -p "$BASE/toolkit/config" "$BASE/toolkit/data"
  ln -s "$BASE/toolkit/config" "$RUNTIME/config"
  ln -s "$BASE/toolkit/data" "$RUNTIME/data"
  chmod -R u+x "$RUNTIME/bin"
  trap 'rm -rf -- "$RUNTIME"' EXIT
  export GENERALSTORE_AYAKALEAF_TOOLKIT="$RUNTIME"
else
  export GENERALSTORE_AYAKALEAF_TOOLKIT="$BASE/toolkit"
fi
`
	return runWSLTimeout(ctx, appDistroName, bootstrap+script, timeout)
}
