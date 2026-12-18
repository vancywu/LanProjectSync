package localharness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func (m *Manager) toolRunCommand(ctx context.Context, workspace Workspace, raw json.RawMessage) (toolResult, error) {
	var input struct {
		Program string   `json:"program"`
		Args    []string `json:"args"`
		Path    string   `json:"path"`
	}
	if err := json.Unmarshal(raw, &input); err != nil || strings.TrimSpace(input.Program) == "" {
		return toolResult{}, errors.New("run_command 需要可执行程序和分开的参数")
	}
	rel, err := workspace.dir(input.Path)
	if err != nil {
		return toolResult{}, err
	}
	cwd := filepath.Join(workspace.Root, filepath.FromSlash(rel))
	cmd := exec.Command(input.Program, input.Args...)
	if cmd.Err != nil {
		return toolResult{}, cmd.Err
	}
	if !filepath.IsAbs(cmd.Path) {
		cmd.Path = filepath.Join(cwd, cmd.Path)
	}
	detail, _ := json.MarshalIndent(map[string]any{
		"program": cmd.Path, "args": input.Args, "path": cwd,
		"access": "命令以当前系统用户的权限运行",
	}, "", "  ")
	// The process timeout starts after the user's decision.
	if !m.ask(ctx, "run_command", cwd, string(detail)) {
		return toolResult{}, errors.New("本机命令未获批准，请停止请求这一操作")
	}
	if workspace.Current != nil && !workspace.Current() {
		return toolResult{}, errors.New("项目配置已变更，请重新选择项目")
	}
	request, stop := context.WithTimeout(ctx, 90*time.Second)
	defer stop()
	cmd = exec.CommandContext(request, cmd.Path, input.Args...)
	cmd.Dir = cwd
	cmd.WaitDelay = 2 * time.Second
	var output commandOutput
	cmd.Stdout, cmd.Stderr = &output, &output
	err = runProjectCommand(cmd)
	result := toolResult{Target: cwd, Summary: "命令执行完成", Output: output.String()}
	if request.Err() != nil {
		err = request.Err()
	}
	return result, err
}

type commandOutput struct {
	bytes.Buffer
	truncated bool
}

func (o *commandOutput) Write(data []byte) (int, error) {
	remaining := maxToolResultBytes - o.Len()
	o.truncated = o.truncated || remaining < len(data)
	_, _ = o.Buffer.Write(data[:min(len(data), remaining)])
	return len(data), nil
}

func (o *commandOutput) String() string {
	text := o.Buffer.String()
	if o.truncated {
		return text + "\n[命令输出已截断]"
	}
	return text
}
