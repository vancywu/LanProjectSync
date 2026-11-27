package engine

import (
	"encoding/json"
	"fmt"
	"lanprojectsync/internal/terminal"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
)

func (s *Service) routeTerminal(w http.ResponseWriter, r *http.Request, body []byte) {
	s.Mu.Lock()
	manager := s.RemoteTerminal
	s.Mu.Unlock()
	if manager == nil {
		if terminal.Supported() {
			s.reply(w, r, http.StatusServiceUnavailable, map[string]string{"error": "终端服务正在初始化，请稍后重试"})
			return
		}
		s.failReply(w, r, fmt.Errorf("此版本不支持远程终端"))
		return
	}
	var cmd terminal.Command
	if json.Unmarshal(body, &cmd) != nil {
		s.failReply(w, r, fmt.Errorf("终端请求格式无效"))
		return
	}
	// The transport authenticates the pairing key, not a client certificate
	// (the server does not request one). Bind the grant to the source address as
	// the best available stable identity; a moved DHCP lease requires reapproval.
	if host, _, splitErr := net.SplitHostPort(r.RemoteAddr); splitErr == nil {
		cmd.Peer = host
	}
	cwd := ""
	projectRoot := ""
	if cmd.Op == "create" {
		if cmd.Project == "" {
			// No project was requested: start in the first shared project so a
			// terminal opens at the project root instead of the user profile.
			s.Mu.Lock()
			chosenName := ""
			var chosen Project
			for name, project := range s.Config.Projects {
				if chosenName == "" || name < chosenName {
					chosenName = name
					chosen = project
				}
			}
			s.Mu.Unlock()
			if chosenName != "" {
				cwd = chosen.Path
				projectRoot = chosen.Path
				if cmd.Name == "" {
					cmd.Name = chosen.Name
				}
			} else {
				cwd, _ = os.UserHomeDir()
			}
		} else {
			s.Mu.Lock()
			project, ok := s.Config.Projects[cmd.Project]
			s.Mu.Unlock()
			if !ok {
				s.failReply(w, r, fmt.Errorf("项目不存在"))
				return
			}
			cwd = project.Path
			projectRoot = project.Path
			if cmd.Name == "" {
				cmd.Name = project.Name
			}
		}
		if cmd.Dir != "" {
			if projectRoot == "" {
				s.failReply(w, r, fmt.Errorf("终端只能在共享项目目录内打开"))
				return
			}
			resolved, err := resolveTerminalDir(projectRoot, cmd.Dir)
			if err != nil {
				s.failReply(w, r, err)
				return
			}
			cwd = resolved
		}
	}
	result, err := manager.Remote(r.Context(), cmd, cwd)
	if err != nil {
		if strings.Contains(err.Error(), "正在重启") {
			s.reply(w, r, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
			return
		}
		s.failReply(w, r, err)
		return
	}
	s.reply(w, r, 200, result)
}

func (s *Service) routePingGet(w http.ResponseWriter, r *http.Request, body []byte) {
	s.reply(w, r, 200, map[string]any{"time": Now()})
}

func (s *Service) routeMetricsGet(w http.ResponseWriter, r *http.Request, body []byte) {
	s.Mu.Lock()
	provider := s.HostMetrics
	s.Mu.Unlock()
	if provider == nil {
		s.failReply(w, r, fmt.Errorf("此设备不支持主机监控"))
		return
	}
	if s.MetricsSlots != nil {
		select {
		case s.MetricsSlots <- struct{}{}:
			defer func() { <-s.MetricsSlots }()
		default:
			s.reply(w, r, http.StatusTooManyRequests, map[string]string{"error": "指标采样繁忙，请稍后重试"})
			return
		}
	}
	snapshot, err := provider.Snapshot()
	if err != nil {
		s.failReply(w, r, err)
		return
	}
	s.reply(w, r, 200, redactMetrics(snapshot))
}

// redactMetrics keeps aggregate counters useful to a paired device while
// removing command lines and usernames, which routinely contain tokens, paths
// and account names. Local diagnostics still use the full snapshot.
func redactMetrics(snapshot any) any {
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return snapshot
	}
	var value map[string]any
	if json.Unmarshal(raw, &value) != nil {
		return snapshot
	}
	if processes, ok := value["processes"].([]any); ok {
		for _, item := range processes {
			if process, ok := item.(map[string]any); ok {
				delete(process, "user")
				delete(process, "command")
			}
		}
	}
	return value
}

func (s *Service) routeUpdatesManifestGet(w http.ResponseWriter, r *http.Request, body []byte) {
	if s.Updates == nil {
		s.failReply(w, r, fmt.Errorf("此设备没有可分享的更新"))
		return
	}
	product := r.URL.Query().Get("product")
	if product == "" {
		product = "lan-project-sync"
	}
	envelope, ok := s.Updates.UpdateManifest(product)
	if !ok || len(envelope) == 0 || len(envelope) > 256*1024 {
		s.failReply(w, r, fmt.Errorf("此设备没有可分享的更新"))
		return
	}
	s.reply(w, r, 200, map[string]json.RawMessage{"manifest": envelope})
}

func (s *Service) routeUpdatesChunkGet(w http.ResponseWriter, r *http.Request, body []byte) {
	if s.Updates == nil {
		s.failReply(w, r, fmt.Errorf("此设备没有可分享的更新"))
		return
	}
	index, parseErr := strconv.Atoi(r.URL.Query().Get("index"))
	if parseErr != nil || index < 0 {
		s.failReply(w, r, fmt.Errorf("更新分块序号无效"))
		return
	}
	product := r.URL.Query().Get("product")
	if product == "" {
		product = "lan-project-sync"
	}
	data, readErr := s.Updates.ReadUpdateChunk(product, r.URL.Query().Get("manifest"), index)
	if readErr != nil {
		s.reply(w, r, 404, map[string]string{"error": readErr.Error()})
		return
	}
	if len(data) > Chunk {
		s.failReply(w, r, fmt.Errorf("更新分块过大"))
		return
	}
	s.replyBytes(w, r, 200, data)
}

func (s *Service) routeInfoGet(w http.ResponseWriter, r *http.Request, body []byte) {
	var v map[string]any
	if json.Unmarshal(body, &v) != nil {
		s.failReply(w, r, fmt.Errorf("请求格式无效"))
		return
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	s.remember(v, host)
	s.reply(w, r, 200, s.info())
}

func (s *Service) routeProgressPost(w http.ResponseWriter, r *http.Request, body []byte) {
	var p Progress
	if json.Unmarshal(body, &p) != nil || p.Done < 0 || p.Total < 0 || len(p.Path) > 4096 {
		s.failReply(w, r, fmt.Errorf("进度无效"))
		return
	}
	s.Mu.Lock()
	for _, j := range s.Jobs {
		if j.Req.RequestID == p.TaskID && !Terminal(j.State) && ShareableProgress(p.Phase) && j.State != "checking" && j.State != "applying" {
			p.TaskID = j.ID
			p.Updated = Now()
			j.Progress = p
			break
		}
	}
	s.Mu.Unlock()
	s.emit("peer-progress", p)
	s.reply(w, r, 200, map[string]bool{"ok": true})
}

func (s *Service) routeProgressGet(w http.ResponseWriter, r *http.Request, body []byte) {
	s.Mu.Lock()
	p := s.Progress
	if task := r.URL.Query().Get("task"); task != "" {
		p = Progress{Phase: "idle"}
		for _, j := range s.Jobs {
			if j.ID == task || j.Req.RequestID == task {
				p = j.Progress
				break
			}
		}
	}
	active := false
	for id, j := range s.Jobs {
		if j.State == "checking" || j.State == "approved" || j.State == "transferring" || j.State == "applying" || j.State == "paused" {
			if p.TaskID == id {
				active = true
				break
			}
		}
	}
	s.Mu.Unlock()
	if !active || !ShareableProgress(p.Phase) {
		p = Progress{TaskID: p.TaskID, Phase: "idle", Updated: p.Updated}
	}
	p.Age = Now() - p.Updated
	s.reply(w, r, 200, p)
}
