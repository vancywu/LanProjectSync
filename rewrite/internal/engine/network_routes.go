package engine

import (
	"bytes"
	"compress/gzip"
	"crypto/hmac"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"lanprojectsync/internal/terminal"
)

func (s *Service) handle(w http.ResponseWriter, r *http.Request) {
	fail := func(e error) { s.reply(w, r, 400, map[string]string{"error": e.Error()}) }
	ts, err := strconv.ParseFloat(r.Header.Get("X-Time"), 64)
	nonce := r.Header.Get("X-Nonce")
	sha := r.Header.Get("X-Digest")
	if err != nil || math.IsNaN(ts) || math.IsInf(ts, 0) || ts < Now()-120 || ts > Now()+120 || len(nonce) != 32 || len(sha) != 64 {
		fail(fmt.Errorf("认证时间或请求无效"))
		return
	}
	if _, err := hex.DecodeString(nonce); err != nil {
		fail(fmt.Errorf("认证随机数无效"))
		return
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if ip := net.ParseIP(host); ip != nil {
		host = ip.String()
	}
	if host == "" {
		host = r.RemoteAddr
	}
	if s.authBlocked(host, time.Now()) {
		s.reply(w, r, 403, map[string]string{"error": "认证尝试过多，请稍后重试"})
		return
	}
	proof := requestMAC(s.Key, r.Method, r.URL.RequestURI(), r.Header.Get("X-Time"), nonce, sha, r.Header.Get("X-Grant"), r.Header.Get("Content-Encoding"))
	if !hmac.Equal([]byte(proof), []byte(r.Header.Get("X-Auth"))) {
		s.recordAuthFailure(host, time.Now())
		s.reply(w, r, 403, map[string]string{"error": "配对码不一致"})
		return
	}
	s.clearAuthFailure(host)
	if err := s.rememberNonce(nonce, time.Now()); err != nil {
		fail(err)
		return
	}
	route := r.URL.Path
	parts := strings.Split(strings.Trim(route, "/"), "/")
	if route == "/fs/download" && r.Method == http.MethodGet {
		if e := s.handleFileDownload(w, r); e != nil {
			fail(e)
		}
		return
	}
	if route == "/fs/batch-download" && r.Method == http.MethodPost {
		committed, e := s.handleFileBatchDownload(w, r, sha)
		if e != nil && !committed {
			fail(e)
		}
		return
	}
	if route == "/fs/batch-upload" && r.Method == http.MethodPut {
		if e := s.handleFileBatchUpload(w, r, sha); e != nil {
			if errors.Is(e, ErrFileExists) {
				s.reply(w, r, http.StatusConflict, map[string]string{"error": e.Error()})
			} else {
				fail(e)
			}
		}
		return
	}
	if route == "/fs/upload" && r.Method == http.MethodPut {
		if e := s.handleFileUpload(w, r, sha); e != nil {
			fail(e)
		}
		return
	}
	if route == "/fs/read-text" && r.Method == http.MethodGet {
		s.handleFileReadText(w, r)
		return
	}
	if route == "/jobs" {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
			return
		}
		select {
		case s.JobSlots <- struct{}{}:
			defer func() { <-s.JobSlots }()
		case <-r.Context().Done():
			return
		case <-s.ctx.Done():
			return
		}
	}
	if r.Method == "PUT" && len(parts) == 3 && parts[0] == "jobs" && parts[2] == "delta" {
		if e := s.receiveDelta(w, r, parts[1]); e != nil {
			fail(e)
		}
		return
	}
	if r.Method == "PUT" && len(parts) == 3 && parts[0] == "jobs" && (parts[2] == "file" || parts[2] == "batch") {
		if e := s.receive(w, r, parts[1], parts[2] == "batch", sha); e != nil {
			fail(e)
		}
		return
	}
	if r.Method == "POST" && len(parts) == 3 && parts[0] == "jobs" && parts[2] == "batch-download" {
		if e := s.sendBatch(w, r, parts[1], sha); e != nil {
			fail(e)
		}
		return
	}
	if r.Method == "POST" && len(parts) == 3 && parts[0] == "jobs" && parts[2] == "delta-pull" {
		if e := s.receiveDeltaPull(w, r, parts[1]); e != nil {
			fail(e)
		}
		return
	}
	if route == "/jobs" && r.Method == http.MethodPost {
		encoding := strings.TrimSpace(strings.ToLower(r.Header.Get("Content-Encoding")))
		if encoding != "" && encoding != "gzip" {
			fail(fmt.Errorf("不支持的请求压缩格式"))
			return
		}
		req, decodeErr := decodeJobRequest(r.Context(), r.Body, encoding, sha)
		if decodeErr != nil {
			fail(decodeErr)
			return
		}
		id, requestErr := s.Request(req)
		if requestErr != nil {
			fail(requestErr)
			return
		}
		s.reply(w, r, 200, map[string]string{"id": id, "state": "waiting"})
		return
	}
	limit := int64(16 * 1024)
	if route == "/jobs" {
		limit = maxJSONBody
	}
	if route == "/progress" {
		limit = 16 * 1024
	}
	if route == "/terminal" {
		limit = 32 * 1024
	}
	if route == "/fs/write-text" {
		limit = 16 * 1024 * 1024
	}
	body, e := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if e != nil || int64(len(body)) > limit || Digest(body) != sha {
		fail(fmt.Errorf("请求校验失败"))
		return
	}
	encoding := strings.TrimSpace(strings.ToLower(r.Header.Get("Content-Encoding")))
	if encoding != "" && (route != "/jobs" || encoding != "gzip") {
		fail(fmt.Errorf("不支持的请求压缩格式"))
		return
	}
	if encoding == "gzip" {
		gz, e := gzip.NewReader(bytes.NewReader(body))
		if e != nil {
			fail(e)
			return
		}
		body, e = io.ReadAll(io.LimitReader(gz, maxJSONBody+1))
		gz.Close()
		if e != nil || int64(len(body)) > maxJSONBody {
			fail(fmt.Errorf("清单解压失败或过大"))
			return
		}
	}
	if route == "/fs/list" && r.Method == http.MethodGet {
		s.handleFileList(w, r)
		return
	}
	if route == "/fs/write-text" && r.Method == http.MethodPost {
		s.handleFileWriteText(w, r, body)
		return
	}
	if route == "/fs/transfer" && r.Method == http.MethodPost {
		s.handleFileTransfer(w, r, body)
		return
	}
	if route == "/fs/op" && r.Method == http.MethodPost {
		s.handleFileOp(w, r, body)
		return
	}
	if len(parts) == 2 && parts[0] == "snapshot" {
		switch r.Method {
		case http.MethodPost:
			id, createErr := s.SnapshotProject(r.Context(), parts[1])
			if createErr != nil {
				if errors.Is(createErr, ErrVSSNetworkPath) {
					w.Header().Set("X-LPS-Snapshot-Unsupported", "network")
				}
				fail(createErr)
				return
			}
			s.reply(w, r, 200, map[string]string{"id": id})
		case http.MethodDelete:
			if deleteErr := s.DeleteProjectSnapshot(r.Context(), parts[1]); deleteErr != nil {
				fail(deleteErr)
				return
			}
			s.reply(w, r, 200, map[string]string{"state": "deleted"})
		default:
			w.Header().Set("Allow", "POST, DELETE")
			http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
		}
		return
	}
	switch {
	case route == "/terminal" && r.Method == http.MethodPost:
		s.Mu.Lock()
		manager := s.RemoteTerminal
		s.Mu.Unlock()
		if manager == nil {
			fail(fmt.Errorf("此版本不支持远程终端"))
			return
		}
		var cmd terminal.Command
		if json.Unmarshal(body, &cmd) != nil {
			fail(fmt.Errorf("终端请求格式无效"))
			return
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
					fail(fmt.Errorf("项目不存在"))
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
					fail(fmt.Errorf("终端只能在共享项目目录内打开"))
					return
				}
				resolved, err := resolveTerminalDir(projectRoot, cmd.Dir)
				if err != nil {
					fail(err)
					return
				}
				cwd = resolved
			}
		}
		result, err := manager.Remote(r.Context(), cmd, cwd)
		if err != nil {
			fail(err)
			return
		}
		s.reply(w, r, 200, result)
	case route == "/ping" && r.Method == http.MethodGet:
		s.reply(w, r, 200, map[string]any{"time": Now()})
	case route == "/metrics" && r.Method == http.MethodGet:
		s.Mu.Lock()
		provider := s.HostMetrics
		s.Mu.Unlock()
		if provider == nil {
			fail(fmt.Errorf("此设备不支持主机监控"))
			return
		}
		snapshot, err := provider.Snapshot()
		if err != nil {
			fail(err)
			return
		}
		s.reply(w, r, 200, snapshot)
	case route == "/updates/manifest" && r.Method == "GET":
		if s.Updates == nil {
			fail(fmt.Errorf("此设备没有可分享的更新"))
			return
		}
		product := r.URL.Query().Get("product")
		if product == "" {
			product = "lan-project-sync"
		}
		envelope, ok := s.Updates.UpdateManifest(product)
		if !ok || len(envelope) == 0 || len(envelope) > 256*1024 {
			fail(fmt.Errorf("此设备没有可分享的更新"))
			return
		}
		s.reply(w, r, 200, map[string]json.RawMessage{"manifest": envelope})
	case route == "/updates/chunk" && r.Method == "GET":
		if s.Updates == nil {
			fail(fmt.Errorf("此设备没有可分享的更新"))
			return
		}
		index, parseErr := strconv.Atoi(r.URL.Query().Get("index"))
		if parseErr != nil || index < 0 {
			fail(fmt.Errorf("更新分块序号无效"))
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
			fail(fmt.Errorf("更新分块过大"))
			return
		}
		s.replyBytes(w, r, 200, data)
	case route == "/info" && r.Method == "GET":
		var v map[string]any
		if json.Unmarshal(body, &v) != nil {
			fail(fmt.Errorf("请求格式无效"))
			return
		}
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		s.remember(v, host)
		s.reply(w, r, 200, s.info())
	case route == "/progress" && r.Method == "POST":
		var p Progress
		if json.Unmarshal(body, &p) != nil || p.Done < 0 || p.Total < 0 || len(p.Path) > 4096 {
			fail(fmt.Errorf("进度无效"))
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
	case route == "/progress" && r.Method == "GET":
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
	case len(parts) == 2 && parts[0] == "manifest" && r.Method == "GET":
		s.Mu.Lock()
		project, ok := s.Config.Projects[parts[1]]
		s.Mu.Unlock()
		if !ok {
			fail(fmt.Errorf("对端项目不存在"))
			return
		}
		var extra []string
		json.Unmarshal([]byte(r.URL.Query().Get("excludes")), &extra)
		rules, e := MergeRules(project.Excludes, extra)
		if e != nil {
			fail(e)
			return
		}
		if e := s.RecoveryError(project.Path); e != nil {
			fail(e)
			return
		}
		scanRoot := project.Path
		if snapshotID := r.URL.Query().Get("snapshot"); snapshotID != "" {
			snapshot, snapshotErr := s.snapshotForProject(snapshotID, parts[1])
			if snapshotErr != nil {
				fail(snapshotErr)
				return
			}
			scanRoot = snapshot.Root
		}
		s.Mu.Lock()
		if s.Reconfiguring {
			s.Mu.Unlock()
			fail(fmt.Errorf("设备正在配对，请稍后重试"))
			return
		}
		s.Scanning++
		s.Mu.Unlock()
		defer func() { s.Mu.Lock(); s.Scanning--; s.Mu.Unlock(); s.emit("state", nil) }()
		m, skipped, e := Scan(r.Context(), scanRoot, rules, r.URL.Query().Get("quick") == "1", s.Config.Parallel, s.Cache, s.Report)
		if e != nil {
			fail(e)
			return
		}
		s.Report(Progress{Phase: "plan"})
		s.replyManifest(w, r, m, skipped)
	case route == "/jobs" && r.Method == "POST":
		var req Request
		if e = json.Unmarshal(body, &req); e != nil {
			fail(e)
			return
		}
		id, e := s.Request(req)
		if e != nil {
			fail(e)
			return
		}
		s.reply(w, r, 200, map[string]string{"id": id, "state": "waiting"})
	case len(parts) >= 2 && parts[0] == "jobs":
		id := parts[1]
		if len(parts) == 2 && r.Method == "GET" {
			v, e := s.Status(id)
			if e != nil {
				fail(e)
			} else {
				s.reply(w, r, 200, v)
			}
			return
		}
		if len(parts) != 3 {
			fail(fmt.Errorf("接口不存在"))
			return
		}
		switch parts[2] {
		case "cancel":
			if r.Method != http.MethodPost {
				w.Header().Set("Allow", http.MethodPost)
				http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
				return
			}
			if !s.Suspend(id, "用户取消，可从历史继续") {
				s.Cancel(id, false)
			}
			s.reply(w, r, 200, map[string]bool{"ok": true})
		case "pause", "resume":
			if r.Method != http.MethodPost {
				w.Header().Set("Allow", http.MethodPost)
				http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
				return
			}
			grant := r.Header.Get("X-Grant")
			if grant == "" {
				fail(fmt.Errorf("传输授权已失效"))
				return
			}
			if e = s.SetPaused(id, "", grant, parts[2] == "pause"); e != nil {
				fail(e)
				return
			}
			s.reply(w, r, 200, map[string]bool{"ok": true})
		case "fail":
			if r.Method != http.MethodPost {
				w.Header().Set("Allow", http.MethodPost)
				http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
				return
			}
			var payload struct {
				Message string `json:"message"`
			}
			if json.Unmarshal(body, &payload) != nil {
				fail(fmt.Errorf("失败信息无效"))
				return
			}
			if e = s.FailAuthorized(id, r.Header.Get("X-Grant"), payload.Message); e != nil {
				fail(e)
				return
			}
			s.reply(w, r, 200, map[string]bool{"ok": true})
		case "file":
			if r.Method != http.MethodGet {
				w.Header().Set("Allow", http.MethodGet)
				http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
				return
			}
			if e = s.send(w, r, id); e != nil {
				fail(e)
			}
		case "delta-signature":
			if r.Method != http.MethodGet {
				w.Header().Set("Allow", http.MethodGet)
				http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
				return
			}
			signature, signatureErr := s.deltaSignature(r.Context(), id, r.Header.Get("X-Grant"), r.URL.Query().Get("path"))
			if signatureErr != nil {
				fail(signatureErr)
				return
			}
			s.reply(w, r, 200, signature)
		case "offset":
			if r.Method != http.MethodGet {
				w.Header().Set("Allow", http.MethodGet)
				http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
				return
			}
			state, offsetErr := s.resumeOffset(id, r.Header.Get("X-Grant"), r.URL.Query().Get("path"))
			if offsetErr != nil {
				fail(offsetErr)
				return
			}
			s.reply(w, r, 200, state)
		case "chunks":
			if r.Method != http.MethodGet {
				w.Header().Set("Allow", http.MethodGet)
				http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
				return
			}
			state, stateErr := s.parallelChunkStatus(id, r.Header.Get("X-Grant"), r.URL.Query().Get("path"))
			if stateErr != nil {
				fail(stateErr)
				return
			}
			s.reply(w, r, 200, state)
		case "resume-request":
			if r.Method != http.MethodPost {
				w.Header().Set("Allow", http.MethodPost)
				http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
				return
			}
			if resumeErr := s.RequestResume(id, r.Header.Get("X-Grant")); resumeErr != nil {
				fail(resumeErr)
				return
			}
			s.reply(w, r, 200, map[string]string{"state": "resume-waiting"})
		case "resume-info":
			if r.Method != http.MethodPost {
				w.Header().Set("Allow", http.MethodPost)
				http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
				return
			}
			reply, resumeErr := s.ResumeInfo(id, r.Header.Get("X-Grant"))
			if resumeErr != nil {
				fail(resumeErr)
				return
			}
			s.reply(w, r, 200, reply)
		case "discard":
			if r.Method != http.MethodPost {
				w.Header().Set("Allow", http.MethodPost)
				http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
				return
			}
			if discardErr := s.DiscardInterrupted(id, r.Header.Get("X-Grant")); discardErr != nil {
				fail(discardErr)
				return
			}
			s.reply(w, r, 200, map[string]string{"state": "cancelled"})
		case "commit":
			if r.Method != http.MethodPost {
				w.Header().Set("Allow", http.MethodPost)
				http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
				return
			}
			job, e := s.authorized(id, r.Header.Get("X-Grant"), "push")
			if e != nil {
				fail(e)
				return
			}
			if e = s.Commit(job); e != nil {
				fail(e)
				return
			}
			v, _ := s.Status(id)
			s.reply(w, r, 200, v)
		case "finish":
			if r.Method != http.MethodPost {
				w.Header().Set("Allow", http.MethodPost)
				http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
				return
			}
			job, e := s.authorized(id, r.Header.Get("X-Grant"), "pull")
			if e != nil {
				fail(e)
				return
			}
			s.Finish(job, "complete", "对端已完成接收")
			s.reply(w, r, 200, map[string]string{"state": "complete"})
		default:
			fail(fmt.Errorf("接口不存在"))
		}
	default:
		s.reply(w, r, 404, map[string]string{"error": "接口不存在"})
	}
}

func (s *Service) RecoveryError(root string) error {
	for _, data := range []string{s.Data, s.Legacy} {
		if data == "" {
			continue
		}
		left, _ := filepath.Abs(root)
		right, _ := filepath.Abs(data)
		left = strings.ToLower(filepath.Clean(left))
		right = strings.ToLower(filepath.Clean(right))
		if left == right || strings.HasPrefix(left, right+string(os.PathSeparator)) || strings.HasPrefix(right, left+string(os.PathSeparator)) {
			return fmt.Errorf("请选择软件数据目录以外的位置")
		}
	}
	for _, base := range []string{s.Data, s.Legacy} {
		if base == "" {
			continue
		}
		records, _ := filepath.Glob(filepath.Join(base, "backups", "*", "journal.json"))
		for _, record := range records {
			body, e := os.ReadFile(record)
			if e != nil {
				continue
			}
			var j Journal
			if json.Unmarshal(body, &j) == nil && strings.EqualFold(filepath.Clean(j.Root), filepath.Clean(root)) && (j.State == "applying" || j.State == "restoring" || j.State == "recovery_required") {
				s.Mu.Lock()
				active := s.Jobs[j.ID] != nil && s.Jobs[j.ID].Applying
				s.Mu.Unlock()
				if active && j.State == "applying" {
					continue
				}
				return fmt.Errorf("该项目有中断事务，请先到历史恢复")
			}
		}
	}
	return nil
}

func planEntryWeight(plan Plan) int64 {
	return int64(len(plan.Source)) + int64(len(plan.Target)) + int64(len(plan.Actions)) + int64(len(plan.Skipped))
}

func normalizeWireManifest(manifest Manifest) (Manifest, error) {
	changed := false
	for name := range manifest {
		if strings.Contains(name, `\`) {
			changed = true
			break
		}
	}
	if !changed {
		return manifest, nil
	}
	out := make(Manifest, len(manifest))
	for name, entry := range manifest {
		canonical := strings.ReplaceAll(name, `\`, "/")
		if _, err := Relative(canonical); err != nil {
			return nil, err
		}
		if _, exists := out[canonical]; exists {
			return nil, fmt.Errorf("路径规范化后重复：%s", canonical)
		}
		out[canonical] = entry
	}
	return out, nil
}

func normalizeWirePlan(plan *Plan) error {
	var err error
	if plan.Source, err = normalizeWireManifest(plan.Source); err != nil {
		return err
	}
	if plan.Target, err = normalizeWireManifest(plan.Target); err != nil {
		return err
	}
	selections := make(map[string]bool, len(plan.Selections))
	for i, name := range plan.Selections {
		canonical := strings.ReplaceAll(name, `\`, "/")
		if canonical != "" {
			if _, err := Relative(canonical); err != nil {
				return err
			}
		}
		if selections[canonical] {
			return fmt.Errorf("同步范围路径规范化后重复：%s", canonical)
		}
		selections[canonical] = true
		plan.Selections[i] = canonical
	}
	skipped := make(map[string]bool, len(plan.Skipped))
	for i, name := range plan.Skipped {
		canonical := strings.ReplaceAll(name, `\`, "/")
		if canonical == "" {
			return fmt.Errorf("跳过路径无效")
		}
		if err := validateSkippedPath(canonical); err != nil {
			return err
		}
		if skipped[canonical] {
			return fmt.Errorf("跳过路径规范化后重复：%s", canonical)
		}
		skipped[canonical] = true
		plan.Skipped[i] = canonical
	}
	actionsChanged := false
	for i := range plan.Actions {
		if strings.Contains(plan.Actions[i].Path, `\`) {
			actionsChanged = true
		}
		canonical := strings.ReplaceAll(plan.Actions[i].Path, `\`, "/")
		if _, err := Relative(canonical); err != nil {
			return err
		}
		plan.Actions[i].Path = canonical
	}
	if actionsChanged {
		// Older Windows senders may sort action paths before replacing their
		// backslashes. That order can differ from the canonical slash order
		// expected by ValidatePlan (for example, `a\\z` and `a1`). Restore the
		// deterministic BuildPlan order after normalizing those wire paths.
		sort.SliceStable(plan.Actions, func(i, j int) bool {
			a, b := plan.Actions[i], plan.Actions[j]
			aDelete, bDelete := a.Op == "delete", b.Op == "delete"
			if aDelete != bDelete {
				return !aDelete
			}
			if !aDelete {
				return a.Path < b.Path
			}
			aDepth, bDepth := strings.Count(a.Path, "/"), strings.Count(b.Path, "/")
			if aDepth != bDepth {
				return aDepth > bDepth
			}
			return a.Path < b.Path
		})
	}
	return nil
}

func (s *Service) retainedPlanEntriesLocked() int64 {
	var total int64
	for _, job := range s.Jobs {
		if job != nil {
			total += planEntryWeight(job.Req.Plan)
		}
	}
	return total
}
