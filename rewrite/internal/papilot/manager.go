package papilot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"lanprojectsync/internal/engine"
)

const (
	nodeVersion    = "22.22.0"
	initialVersion = "0.15.0"
	listenPort     = 17274
	npmLatest      = "https://registry.npmjs.org/papilot/latest"
)

var stableVersion = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

type Status struct {
	Installed       bool   `json:"installed"`
	Running         bool   `json:"running"`
	Version         string `json:"version"`
	PreviousVersion string `json:"previous_version"`
	LatestVersion   string `json:"latest_version"`
	UpdateAvailable bool   `json:"update_available"`
	URL             string `json:"url"`
	Operation       string `json:"operation"`
	Progress        string `json:"progress"`
	Error           string `json:"error"`
	DataDir         string `json:"data_dir"`
	LogFile         string `json:"log_file"`
}

type savedState struct {
	Current  string `json:"current"`
	Previous string `json:"previous,omitempty"`
}

type Manager struct {
	mu       sync.Mutex
	logMu    sync.Mutex
	root     string
	versions string
	nodeHome string
	dataDir  string
	cacheDir string
	logDir   string
	state    Status
	current  string
	previous string
	proc     *managedProcess
	closing  bool
	opCancel context.CancelFunc
	opDone   chan struct{}
}

func NewManager(root string) *Manager {
	root, _ = filepath.Abs(root)
	m := &Manager{
		root:     root,
		versions: filepath.Join(root, "versions"),
		nodeHome: filepath.Join(root, "node", nodeVersion),
		dataDir:  filepath.Join(root, "data"),
		cacheDir: filepath.Join(root, "cache"),
		logDir:   filepath.Join(root, "logs"),
		state: Status{
			DataDir: filepath.Join(root, "data"),
			LogFile: filepath.Join(root, "logs", "papilot.log"),
		},
	}
	if raw, err := os.ReadFile(filepath.Join(root, "state.json")); err == nil {
		var saved savedState
		if json.Unmarshal(raw, &saved) == nil &&
			((saved.Current == "" && saved.Previous == "") ||
				(stableVersion.MatchString(saved.Current) && (saved.Previous == "" || stableVersion.MatchString(saved.Previous)))) {
			m.current, m.previous = saved.Current, saved.Previous
		} else {
			m.state.Error = "Papilot 管理状态无法读取；重装可保留现有数据。"
		}
	}
	m.refreshLocked()
	return m
}

func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.refreshLocked()
	return m.state
}

func (m *Manager) Busy(ctx context.Context) (bool, error) {
	p := m.runningProcess()
	if p == nil {
		return false, nil
	}
	return p.canSwitch(ctx)
}

// StopForMaintenance stops an idle Papilot before the desktop app resets or updates.
func (m *Manager) StopForMaintenance(ctx context.Context) error {
	ctx, finish, err := m.startOperation(ctx, "stopping")
	if err != nil {
		return err
	}
	busy, err := m.Busy(ctx)
	if err != nil {
		err = fmt.Errorf("读取 Papilot 活动状态失败：%w", err)
	} else if busy {
		err = errors.New("请先在论文写作面板处理完 Papilot 任务和编译。")
	} else {
		err = m.stopCurrent(ctx, false)
	}
	finish(err)
	return err
}

func (m *Manager) versionInstalled(version string) bool {
	if version == "" || !fileExists(nodeExecutable(m.nodeHome)) {
		return false
	}
	root := filepath.Join(m.versionDir(version), "node_modules", "papilot")
	return fileExists(filepath.Join(root, "package.json")) && fileExists(filepath.Join(root, "bin", "papilot.mjs"))
}

func (m *Manager) refreshLocked() {
	m.state.Version = m.current
	m.state.PreviousVersion = m.previous
	m.state.Installed = m.versionInstalled(m.current)
	m.state.UpdateAvailable = m.state.Installed && m.state.LatestVersion != "" && versionGreater(m.state.LatestVersion, m.current)
	if m.proc == nil {
		m.state.Running = false
		if m.state.Operation != "starting" && m.state.Operation != "updating" && m.state.Operation != "reinstalling" && m.state.Operation != "installing" {
			m.state.URL = ""
		}
	}
}

func (m *Manager) processExited(p *managedProcess, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.proc != p {
		return
	}
	m.proc = nil
	m.state.Running, m.state.URL = false, ""
	if !m.closing && m.state.Operation == "" {
		if err != nil {
			m.state.Error = "Papilot 服务已退出：" + err.Error()
		} else {
			m.state.Error = ""
		}
	}
}

func (m *Manager) Install() error {
	return m.begin("installing", func(ctx context.Context) error {
		if m.currentVersion() != "" {
			return errors.New("Papilot 已安装；可启动、更新或重装当前版本。")
		}
		return m.installAndActivate(ctx, initialVersion, "installing")
	})
}

func (m *Manager) Start() error {
	return m.begin("starting", func(ctx context.Context) error {
		version := m.currentVersion()
		if version == "" {
			return errors.New("请先安装 Papilot。")
		}
		if !m.versionInstalled(version) {
			return errors.New("Papilot 运行文件不完整，请重装。")
		}
		return m.startVersion(ctx, version)
	})
}

func (m *Manager) Stop() error {
	return m.begin("stopping", func(ctx context.Context) error {
		return m.stopCurrent(ctx, true)
	})
}

func (m *Manager) CheckUpdate() error {
	return m.begin("checking", func(ctx context.Context) error {
		version, err := m.fetchLatest(ctx)
		if err != nil {
			return err
		}
		m.setLatest(version)
		m.setProgress("Papilot " + version + " 是最新稳定版。")
		return nil
	})
}

func (m *Manager) Update() error {
	return m.begin("updating", func(ctx context.Context) error {
		version, err := m.fetchLatest(ctx)
		if err != nil {
			return err
		}
		m.setLatest(version)
		current := m.currentVersion()
		if current == "" {
			return m.installAndActivate(ctx, version, "installing")
		}
		if !versionGreater(version, current) {
			m.setProgress("当前已是最新稳定版。")
			return nil
		}
		return m.installAndActivate(ctx, version, "updating")
	})
}

func (m *Manager) Reinstall() error {
	return m.begin("reinstalling", func(ctx context.Context) error {
		version := m.currentVersion()
		if version == "" {
			version = initialVersion
		}
		return m.installAndActivate(ctx, version, "reinstalling")
	})
}

func (m *Manager) Uninstall(purgeData bool) error {
	return m.begin("uninstalling", func(ctx context.Context) error {
		if err := m.stopCurrent(ctx, true); err != nil {
			return err
		}
		if purgeData {
			if err := os.RemoveAll(m.root); err != nil {
				return fmt.Errorf("删除 Papilot 数据失败：%w", err)
			}
			m.mu.Lock()
			m.current, m.previous = "", ""
			m.state.LatestVersion = ""
			m.state.Error = ""
			m.state.Progress = ""
			m.mu.Unlock()
			return nil
		}
		for _, path := range []string{m.versions, filepath.Join(m.root, "node"), m.cacheDir, m.logDir, filepath.Join(m.root, "rollback"), filepath.Join(m.root, "supervisor.mjs")} {
			if err := os.RemoveAll(path); err != nil {
				return fmt.Errorf("移除 Papilot 运行文件失败：%w", err)
			}
		}
		if err := os.Remove(filepath.Join(m.root, "state.json")); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("移除 Papilot 版本状态失败：%w", err)
		}
		m.mu.Lock()
		m.current, m.previous = "", ""
		m.state.LatestVersion = ""
		m.state.Progress = ""
		m.mu.Unlock()
		return nil
	})
}

func (m *Manager) begin(operation string, work func(context.Context) error) error {
	ctx, finish, err := m.startOperation(context.Background(), operation)
	if err != nil {
		return err
	}
	go func() { finish(work(ctx)) }()
	return nil
}

func (m *Manager) startOperation(parent context.Context, operation string) (context.Context, func(error), error) {
	m.mu.Lock()
	if m.closing {
		m.mu.Unlock()
		return nil, nil, errors.New("GeneralStore 正在关闭。")
	}
	if m.state.Operation != "" {
		m.mu.Unlock()
		return nil, nil, errors.New("Papilot 正在执行其他操作。")
	}
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	m.opCancel, m.opDone = cancel, done
	m.state.Operation = operation
	m.state.Progress = ""
	m.state.Error = ""
	m.mu.Unlock()

	return ctx, func(err error) {
		m.mu.Lock()
		m.state.Operation = ""
		m.state.Progress = ""
		if err != nil && !errors.Is(err, context.Canceled) {
			m.state.Error = err.Error()
		} else if err == nil {
			m.state.Error = ""
		}
		m.opCancel = nil
		m.refreshLocked()
		cancel()
		close(done)
		m.mu.Unlock()
	}, nil
}

func (m *Manager) installAndActivate(ctx context.Context, version, operation string) error {
	if !supportedRuntime() {
		return errors.New("Papilot 集成目前支持 Windows x64 与 macOS Apple Silicon。")
	}
	if err := m.ensureNode(ctx); err != nil {
		return err
	}
	m.setProgress("下载并安装 Papilot " + version + "…")
	stage, err := m.installVersion(ctx, version)
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err := ctx.Err(); err != nil {
		return err
	}
	return m.activateStage(ctx, version, stage, operation)
}

func (m *Manager) activateStage(ctx context.Context, version, stage, operation string) error {
	oldVersion := m.currentVersion()
	wasRunning := m.runningProcess() != nil
	if wasRunning {
		if err := m.stopCurrent(ctx, true); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	restartOld := func(cause error) error {
		if wasRunning && ctx.Err() == nil {
			restartCtx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			if err := m.startVersion(restartCtx, oldVersion); err != nil {
				return errors.Join(cause, fmt.Errorf("重新启动 Papilot %s 失败：%w", oldVersion, err))
			}
		}
		return cause
	}
	backupDir, err := m.backupDatabase(ctx)
	if err != nil {
		return restartOld(err)
	}
	keepBackup := false
	defer func() {
		if backupDir != "" && !keepBackup {
			_ = os.RemoveAll(backupDir)
		}
	}()
	if err := ctx.Err(); err != nil {
		return err
	}

	target := m.versionDir(version)
	oldTarget := ""
	if pathExists(target) {
		oldTarget = filepath.Join(m.root, "rollback", version+"-"+strconv.FormatInt(time.Now().UnixNano(), 10))
		if err := os.MkdirAll(filepath.Dir(oldTarget), 0700); err != nil {
			return restartOld(err)
		}
		if err := os.Rename(target, oldTarget); err != nil {
			return restartOld(fmt.Errorf("暂存 Papilot %s 失败：%w", version, err))
		}
	}
	restoreTarget := func() error {
		if oldTarget != "" {
			if err := os.Rename(oldTarget, target); err != nil {
				return fmt.Errorf("将 Papilot %s 从 %s 恢复失败：%w", version, oldTarget, err)
			}
		}
		return nil
	}
	if err := os.Rename(stage, target); err != nil {
		cause := fmt.Errorf("启用 Papilot %s 失败：%w", version, err)
		if restoreErr := restoreTarget(); restoreErr != nil {
			return errors.Join(cause, restoreErr)
		}
		return restartOld(cause)
	}

	rollback := func(cause error) error {
		keepBackup = true
		if err := m.stopCurrent(context.Background(), false); err != nil {
			if backupDir != "" {
				return errors.Join(cause, err, fmt.Errorf("Papilot 数据备份保存在 %s", backupDir))
			}
			return errors.Join(cause, err)
		}
		if err := m.restoreDatabase(backupDir); err != nil {
			return errors.Join(cause, fmt.Errorf("恢复 Papilot 数据失败（备份：%s）：%w", backupDir, err))
		}
		keepBackup = false
		if err := os.RemoveAll(target); err != nil {
			return errors.Join(cause, fmt.Errorf("移除未启用的 Papilot %s 失败：%w", version, err))
		}
		if err := restoreTarget(); err != nil {
			return errors.Join(cause, err)
		}
		return restartOld(cause)
	}

	m.setProgress("启动并检查 Papilot " + version + "…")
	if err := m.startVersion(ctx, version); err != nil {
		return rollback(fmt.Errorf("Papilot %s 启动检查失败：%w", version, err))
	}

	m.mu.Lock()
	oldPrevious := m.previous
	m.current = version
	if oldVersion != "" && oldVersion != version {
		m.previous = oldVersion
	}
	if err := m.saveStateLocked(); err != nil {
		m.current, m.previous = oldVersion, oldPrevious
		m.mu.Unlock()
		m.setProgress("保存版本状态失败，正在恢复旧版本…")
		return rollback(fmt.Errorf("保存 Papilot 版本状态失败：%w", err))
	}
	m.refreshLocked()
	m.mu.Unlock()
	if oldTarget != "" {
		_ = os.RemoveAll(oldTarget)
	}
	if operation == "installing" {
		m.setProgress("Papilot " + version + " 已安装并启动。")
	}
	return nil
}

func (m *Manager) startVersion(ctx context.Context, version string) error {
	if p := m.runningProcess(); p != nil {
		return nil
	}
	if err := m.ensureDesktopMarker(); err != nil {
		return err
	}
	p, err := newManagedProcess(m, version)
	if err != nil {
		return err
	}
	m.mu.Lock()
	if m.closing {
		m.mu.Unlock()
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = p.stop(stopCtx, true)
		stopCancel()
		return errors.New("GeneralStore 正在关闭。")
	}
	m.proc = p
	m.mu.Unlock()

	startupCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	url, err := p.waitReady(startupCtx)
	if err == nil {
		err = waitHealth(startupCtx, url, p.done)
	}
	if err == nil {
		err = checkEmbed(startupCtx, url)
	}
	select {
	case <-p.done:
		if err == nil {
			err = errors.New("Papilot 服务在健康检查完成后退出。")
		}
	default:
	}
	if err != nil {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
		stopErr := p.stop(stopCtx, true)
		stopCancel()
		if stopErr != nil {
			return errors.Join(err, fmt.Errorf("停止 Papilot 进程失败：%w", stopErr))
		}
		m.mu.Lock()
		if m.proc == p {
			m.proc = nil
		}
		m.state.Running, m.state.URL = false, ""
		m.mu.Unlock()
		return err
	}
	m.mu.Lock()
	select {
	case <-p.done:
		m.mu.Unlock()
		return errors.New("Papilot 服务在启动确认时退出。")
	default:
	}
	if m.closing {
		m.mu.Unlock()
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = p.stop(stopCtx, true)
		stopCancel()
		return errors.New("GeneralStore 正在关闭。")
	}
	m.state.Running, m.state.URL = true, url
	m.mu.Unlock()
	return nil
}

func (m *Manager) stopCurrent(ctx context.Context, waitIdle bool) error {
	p := m.runningProcess()
	if p == nil {
		return nil
	}
	if waitIdle {
		if err := m.waitIdle(ctx, p); err != nil {
			return err
		}
	}
	stopCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	err := p.stop(stopCtx, false)
	cancel()
	if err != nil {
		forceCtx, forceCancel := context.WithTimeout(context.Background(), 5*time.Second)
		forceErr := p.stop(forceCtx, true)
		forceCancel()
		if forceErr != nil {
			return fmt.Errorf("停止 Papilot 失败：%w；结束服务进程失败：%v", err, forceErr)
		}
		err = nil
	}
	m.mu.Lock()
	if m.proc == p {
		m.proc = nil
	}
	m.state.Running, m.state.URL = false, ""
	m.mu.Unlock()
	return err
}

func (m *Manager) stopProcess(ctx context.Context, force bool) error {
	p := m.runningProcess()
	if p == nil {
		return nil
	}
	return p.stop(ctx, force)
}

func (m *Manager) waitIdle(ctx context.Context, p *managedProcess) error {
	for {
		busy, err := p.canSwitch(ctx)
		if err != nil {
			return fmt.Errorf("读取 Papilot 活动状态失败：%w", err)
		}
		if !busy {
			return nil
		}
		m.setProgress("等待 Papilot 中的任务、待回复事项和编译结束；仍可在此页面继续处理。")
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.done:
			return errors.New("Papilot 服务已停止。")
		case <-time.After(2 * time.Second):
		}
	}
}

func (m *Manager) setLatest(version string) {
	m.mu.Lock()
	m.state.LatestVersion = version
	m.refreshLocked()
	m.mu.Unlock()
}

func (m *Manager) setProgress(progress string) {
	m.mu.Lock()
	m.state.Progress = progress
	m.mu.Unlock()
}

func (m *Manager) currentVersion() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.current
}

func (m *Manager) runningProcess() *managedProcess {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.proc
}

func (m *Manager) versionDir(version string) string {
	return filepath.Join(m.versions, version)
}

func (m *Manager) saveStateLocked() error {
	if err := os.MkdirAll(m.root, 0700); err != nil {
		return err
	}
	return engine.AtomicJSON(filepath.Join(m.root, "state.json"), savedState{Current: m.current, Previous: m.previous})
}

func (m *Manager) ensureDesktopMarker() error {
	if err := os.MkdirAll(m.dataDir, 0700); err != nil {
		return err
	}
	marker := filepath.Join(m.dataDir, "desktop-demo.json")
	if fileExists(marker) {
		return nil
	}
	return os.WriteFile(marker, []byte("{}\n"), 0600)
}

func (m *Manager) appendLog(line string) {
	if strings.TrimSpace(line) == "" {
		return
	}
	m.logMu.Lock()
	defer m.logMu.Unlock()
	if os.MkdirAll(m.logDir, 0700) != nil {
		return
	}
	file, err := os.OpenFile(filepath.Join(m.logDir, "papilot.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	_, _ = fmt.Fprintf(file, "%s %s\n", time.Now().Format(time.RFC3339), strings.TrimRight(line, "\r\n"))
	_ = file.Close()
}

func (m *Manager) Close(ctx context.Context) error {
	m.mu.Lock()
	m.closing = true
	if m.opCancel != nil {
		m.opCancel()
	}
	done := m.opDone
	m.mu.Unlock()
	if done != nil {
		<-done
	}
	if m.runningProcess() == nil {
		return nil
	}
	stopCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := m.stopCurrent(stopCtx, false); err != nil {
		_ = m.stopProcess(context.Background(), true)
		return err
	}
	return nil
}

func waitHealth(ctx context.Context, baseURL string, stopped <-chan struct{}) error {
	client := &http.Client{Timeout: 3 * time.Second}
	endpoint := strings.TrimRight(baseURL, "/") + "/api/health?busy=1"
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err == nil {
			resp, requestErr := client.Do(req)
			if requestErr == nil {
				resp.Body.Close()
				if resp.StatusCode >= 200 && resp.StatusCode < 300 {
					return nil
				}
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("Papilot 健康检查超时：%w", ctx.Err())
		case <-stopped:
			return errors.New("Papilot 服务在健康检查完成前退出。")
		case <-ticker.C:
		}
	}
}

func checkEmbed(ctx context.Context, baseURL string) error {
	endpoint := strings.TrimRight(baseURL, "/") + "/"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("Papilot 页面无法加载：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("Papilot 页面返回 HTTP %d。", resp.StatusCode)
	}
	hasFramePolicy := false
	for _, policy := range resp.Header.Values("Content-Security-Policy") {
		for _, directive := range strings.Split(policy, ";") {
			fields := strings.Fields(strings.TrimSpace(directive))
			if len(fields) > 0 && strings.EqualFold(fields[0], "frame-ancestors") {
				hasFramePolicy = true
				allowsHostPage := false
				for _, source := range fields[1:] {
					if source == "*" || strings.EqualFold(source, "'self'") || strings.EqualFold(source, "http:") {
						allowsHostPage = true
						break
					}
				}
				if !allowsHostPage {
					return errors.New("Papilot 页面策略禁止嵌入 GeneralStore。")
				}
			}
		}
	}
	if !hasFramePolicy {
		for _, value := range resp.Header.Values("X-Frame-Options") {
			if !strings.EqualFold(strings.TrimSpace(value), "SAMEORIGIN") {
				return errors.New("Papilot 页面禁止嵌入 GeneralStore。")
			}
		}
	}
	return nil
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func pathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func versionGreater(a, b string) bool {
	parse := func(value string) ([3]int, bool) {
		var parts [3]int
		if !stableVersion.MatchString(value) {
			return parts, false
		}
		pieces := strings.Split(value, ".")
		for i := range parts {
			parts[i], _ = strconv.Atoi(pieces[i])
		}
		return parts, true
	}
	left, okLeft := parse(a)
	right, okRight := parse(b)
	if !okLeft || !okRight {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return left[i] > right[i]
		}
	}
	return false
}
