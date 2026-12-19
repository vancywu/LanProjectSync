package localharness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func (m *Manager) toolRunCommand(ctx context.Context, workspace Workspace, raw json.RawMessage) (toolResult, error) {
	var input struct {
		Program        string   `json:"program"`
		Args           []string `json:"args"`
		Path           string   `json:"path"`
		TimeoutSeconds int      `json:"timeout_seconds"`
	}
	if err := json.Unmarshal(raw, &input); err != nil || strings.TrimSpace(input.Program) == "" {
		return toolResult{}, errors.New("run_command 需要可执行程序和分开的参数")
	}
	if input.TimeoutSeconds < 0 || input.TimeoutSeconds > 1800 {
		return toolResult{}, errors.New("命令运行时限须在 1 到 1800 秒之间")
	}
	if input.TimeoutSeconds == 0 {
		input.TimeoutSeconds = 90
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
		"access": "命令以当前系统用户的权限运行", "timeout_seconds": input.TimeoutSeconds,
	}, "", "  ")
	// The process timeout starts after the user's decision.
	if !m.ask(ctx, "run_command", cwd, string(detail)) {
		return toolResult{}, errors.New("本机命令未获批准，请停止请求这一操作")
	}
	if workspace.Current != nil && !workspace.Current() {
		return toolResult{}, errors.New("项目配置已变更，请重新选择项目")
	}
	request, stop := context.WithTimeout(ctx, time.Duration(input.TimeoutSeconds)*time.Second)
	defer stop()
	cmd = exec.CommandContext(request, cmd.Path, input.Args...)
	cmd.Dir = cwd
	cmd.WaitDelay = 2 * time.Second
	output := commandOutput{limit: maxToolResultBytes - 256}
	cmd.Stdout, cmd.Stderr = &output, &output
	err = runProjectCommand(cmd)
	result := toolResult{Target: cwd, Summary: "命令执行完成", Output: output.String()}
	if errors.Is(request.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
		err = fmt.Errorf("命令超过 %d 秒的批准时限", input.TimeoutSeconds)
	} else if request.Err() != nil {
		err = request.Err()
	}
	return result, err
}

type commandOutput struct {
	limit      int
	head, tail []byte
	truncated  bool
}

func (o *commandOutput) Write(data []byte) (int, error) {
	written := len(data)
	take := min(o.limit/2-len(o.head), len(data))
	o.head = append(o.head, data[:take]...)
	data = data[take:]
	tailLimit := o.limit - o.limit/2
	if len(data) >= tailLimit {
		o.truncated = o.truncated || len(o.tail)+len(data) > tailLimit
		o.tail = append(o.tail[:0], data[len(data)-tailLimit:]...)
	} else {
		if discard := len(o.tail) + len(data) - tailLimit; discard > 0 {
			n := copy(o.tail, o.tail[discard:])
			o.tail = o.tail[:n]
			o.truncated = true
		}
		o.tail = append(o.tail, data...)
	}
	return written, nil
}

func (o *commandOutput) String() string {
	if o.truncated {
		return strings.ToValidUTF8(string(o.head), "") + "\n[省略中间命令输出]\n" + strings.ToValidUTF8(string(o.tail), "")
	}
	return string(o.head) + string(o.tail)
}

func commandPreview(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	output := commandOutput{limit: limit}
	_, _ = output.Write([]byte(text))
	return output.String()
}
