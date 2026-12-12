package localharness

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"lanprojectsync/internal/taijiweb"
)

const runtimeVersion = "0.2.2-rc.5"

type runtimeView struct {
	Node      bool   `json:"node"`
	Installed bool   `json:"installed"`
	Version   string `json:"version"`
}

func runtimeDirectory(data string) string {
	return filepath.Join(data, "local-harness", "dsh-"+runtimeVersion)
}

func runtimeEntry(dir string) string {
	return filepath.Join(dir, "node_modules", "@deepseek-ai", "dsh", "lib", "bin.js")
}

func inspectRuntime(data string) runtimeView {
	_, nodeErr := exec.LookPath("node")
	file, entryErr := os.Stat(runtimeEntry(runtimeDirectory(data)))
	return runtimeView{Node: nodeErr == nil, Installed: entryErr == nil && !file.IsDir(), Version: runtimeVersion}
}

func installRuntime(ctx context.Context, data string) error {
	node, err := exec.LookPath("node")
	if err != nil {
		return errors.New("请先安装 Node.js 24.9 或更新版本")
	}
	if inspectRuntime(data).Installed {
		return nil
	}
	target := runtimeDirectory(data)
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(filepath.Dir(target), "install-dsh-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)

	args := []string{"install", "--prefix", stage, "--ignore-scripts", "--no-audit", "--no-fund",
		"--save-exact", "--registry=https://registry.npmjs.org", "@deepseek-ai/dsh@" + runtimeVersion}
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		npm := filepath.Join(filepath.Dir(node), "node_modules", "npm", "bin", "npm-cli.js")
		if _, err := os.Stat(npm); err != nil {
			return errors.New("未找到 Node.js 安装目录下的 npm")
		}
		cmd = exec.CommandContext(ctx, node, append([]string{npm}, args...)...)
	} else {
		cmd = exec.CommandContext(ctx, "npm", args...)
	}
	hideProcessWindow(cmd)
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("安装 DeepSeek Harness 失败: %w", err)
	}
	probe := exec.CommandContext(ctx, node, runtimeEntry(stage), "--version")
	hideProcessWindow(probe)
	version, err := probe.Output()
	if err != nil || strings.TrimSpace(string(version)) != runtimeVersion {
		return errors.New("DeepSeek Harness 无法启动，请检查 Node.js 版本")
	}
	return os.Rename(stage, target)
}

type runner struct {
	sdk     *sdkProcess
	server  *http.Server
	session string
	mu      sync.Mutex
	active  context.Context
}

type runnerConfig struct {
	Data, Project, MCPExecutable string
}

func startRunner(ctx, startup context.Context, cfg runnerConfig, client taijiweb.Completer, model func() string, session string, resume bool, bridge taijiweb.ToolBridge, approve func(context.Context, string, string) bool) (*runner, error) {
	node, err := exec.LookPath("node")
	if err != nil {
		return nil, errors.New("请先安装 Node.js 24.9 或更新版本")
	}
	entry := runtimeEntry(runtimeDirectory(cfg.Data))
	if _, err := os.Stat(entry); err != nil {
		return nil, errors.New("请先安装 DeepSeek Harness")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	key := rand.Text()
	run := &runner{session: session}
	gateway := taijiweb.HarnessGateway(client, model, key, bridge)
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			run.serveTurn(w, r, gateway)
		}),
		ReadHeaderTimeout: 5 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	go func() { _ = server.Serve(listener) }()
	ready := false
	defer func() {
		if !ready {
			_ = server.Close()
			_ = listener.Close()
		}
	}()

	home := filepath.Join(cfg.Data, "local-harness", "home")
	if err := os.MkdirAll(home, 0700); err != nil {
		return nil, err
	}
	config, err := os.CreateTemp(home, "profile-*.json")
	if err != nil {
		return nil, err
	}
	defer os.Remove(config.Name())
	encodeErr := json.NewEncoder(config).Encode(profile(cfg, "http://"+listener.Addr().String()+"/v1"))
	closeErr := config.Close()
	if err := errors.Join(encodeErr, closeErr); err != nil {
		return nil, err
	}

	cmd := exec.CommandContext(ctx, node, entry, "--profile", "sdk", "--patch", config.Name())
	cmd.Dir = cfg.Project
	cmd.Env = append(os.Environ(), "DSH_HOME="+home, "DSH_PERMISSION_MODE=workspace-write",
		"DSH_PRIMARY_RUNTIME=", "GENERALSTORE_DSH_KEY="+key,
		"NO_PROXY="+strings.TrimLeft(os.Getenv("NO_PROXY")+",127.0.0.1,localhost", ","))
	hideProcessWindow(cmd)
	sdk, err := startSDK(ctx, cmd, approve)
	if err != nil {
		return nil, err
	}
	var hello struct {
		ServerInfo struct {
			Name string `json:"name"`
		} `json:"serverInfo"`
	}
	err = sdk.call(startup, "initialize", map[string]any{
		"cwd": cfg.Project, "provider": "generalstore", "model": taijiweb.LocalModel, "approvalRequests": true,
	}, &hello)
	if err == nil && hello.ServerInfo.Name != "deepseek-harness-sdk-runtime" {
		err = errors.New("DeepSeek Harness 握手失败")
	}
	if err == nil && resume {
		err = sdk.call(startup, "session/resume", map[string]string{"sessionId": session}, nil)
	}
	if err != nil {
		sdk.shutdown()
		return nil, err
	}
	ready = true
	run.sdk, run.server = sdk, server
	return run, nil
}

func profile(cfg runnerConfig, endpoint string) []map[string]any {
	route := map[string]any{
		"api": "openai-completions", "baseURL": endpoint, "apiKeyEnv": "GENERALSTORE_DSH_KEY",
		"compat":      map[string]any{"maxTokensField": "max_tokens", "supportsDeveloperRole": false},
		"retryPolicy": map[string]any{"mode": "normal", "maxRetries": 0},
		"models":      []map[string]any{{"id": taijiweb.LocalModel, "contextWindow": 32768, "maxTokens": 4096}},
	}
	patch := []map[string]any{
		{"id": "llm-pi-ai", "config": map[string]any{"providers": map[string]any{"generalstore": route}}},
		{"id": "tool-plugin-manager", "disabled": true},
	}
	if cfg.MCPExecutable != "" {
		patch = append(patch, map[string]any{"insert": []map[string]any{{
			"id": "mcp-generalstore", "name": "@deepseek-ai/dsh-mcp-client", "config": map[string]any{
				"serverName": "generalstore", "transport": "stdio", "command": cfg.MCPExecutable,
				"args": []string{"--mcp", "--data", cfg.Data}, "startupTimeoutMs": 5000,
			},
		}}})
	}
	return patch
}

func (r *runner) serveTurn(w http.ResponseWriter, request *http.Request, gateway http.Handler) {
	if request.Method != http.MethodPost {
		gateway.ServeHTTP(w, request)
		return
	}
	r.mu.Lock()
	active := r.active
	r.mu.Unlock()
	if active == nil || active.Err() != nil {
		http.Error(w, "Assistant turn ended", http.StatusConflict)
		return
	}
	ctx, cancel := context.WithCancel(request.Context())
	stop := context.AfterFunc(active, cancel)
	defer cancel()
	defer stop()
	gateway.ServeHTTP(w, request.WithContext(taijiweb.WithTurnOptions(ctx, taijiweb.TurnOptionsFrom(active))))
}

func (r *runner) turn(ctx context.Context, text string) (accepted, idle bool, err error) {
	if err := ctx.Err(); err != nil {
		return false, true, err
	}
	r.mu.Lock()
	r.active = ctx
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.active = nil
		r.mu.Unlock()
	}()

	err = r.sdk.call(ctx, "session/prompt", map[string]any{
		"sessionId": r.session, "contentBlocks": []map[string]string{{"type": "text", "text": text}},
	}, nil)
	if err != nil {
		return false, false, err
	}
	params := map[string]string{"sessionId": r.session}
	err = r.sdk.call(ctx, "session/wait", params, nil)
	if ctx.Err() == nil {
		return true, true, err
	}
	settle, cancel := context.WithTimeout(r.sdk.ctx, 5*time.Second)
	defer cancel()
	_ = r.sdk.call(settle, "session/wait", params, nil)
	return true, settle.Err() == nil, ctx.Err()
}

func (r *runner) close() {
	_ = r.server.Close()
	r.sdk.shutdown()
}
