package localharness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"time"

	"lanprojectsync/internal/webchat"
)

var deepSeekProjectTools = []deepSeekTool{
	deepSeekToolDefinition("list_dir", "列出项目内目录，空路径表示项目根目录。",
		`{"type":"object","properties":{"path":{"type":"string"}}}`),
	deepSeekToolDefinition("read", "按行读取项目文本。offset 从 1 开始。",
		`{"type":"object","properties":{"file_path":{"type":"string"},"offset":{"type":"integer"},"limit":{"type":"integer"}},"required":["file_path"]}`),
	deepSeekToolDefinition("glob", "按通配符查找项目文件。",
		`{"type":"object","properties":{"pattern":{"type":"string"},"path":{"type":"string"}},"required":["pattern"]}`),
	deepSeekToolDefinition("grep", "在项目文本中搜索关键词或正则表达式。",
		`{"type":"object","properties":{"pattern":{"type":"string"},"path":{"type":"string"},"glob":{"type":"string"},"case_insensitive":{"type":"boolean"}},"required":["pattern"]}`),
	deepSeekToolDefinition("write", "创建或整体覆盖项目文件，需本机批准。",
		`{"type":"object","properties":{"file_path":{"type":"string"},"content":{"type":"string"}},"required":["file_path","content"]}`),
	deepSeekToolDefinition("edit", "精确替换文件中的一段文本。先读取文件，修改需本机批准。",
		`{"type":"object","properties":{"file_path":{"type":"string"},"old_string":{"type":"string"},"new_string":{"type":"string"},"replace_all":{"type":"boolean"}},"required":["file_path","old_string","new_string"]}`),
	deepSeekToolDefinition("todo_write", "更新任务清单。",
		`{"type":"object","properties":{"todos":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"},"content":{"type":"string"},"status":{"type":"string","enum":["pending","in_progress","completed"]}},"required":["id","content","status"]}}},"required":["todos"]}`),
	deepSeekToolDefinition("run_command", "在项目目录运行一个非交互命令，参数按数组逐项传入，需本机批准。",
		`{"type":"object","properties":{"program":{"type":"string"},"args":{"type":"array","items":{"type":"string"}},"path":{"type":"string"}},"required":["program"]}`),
}

func (m *Manager) sendDeepSeekTurn(ctx context.Context, executor *deepSeekClient, planner webChat, model string, workspace Workspace, text string, options webchat.TurnOptions) (turnErr error) {
	if workspace.Current != nil && !workspace.Current() {
		return errors.New("项目配置已变更，请重新选择项目")
	}
	var answer string
	var fileChanges []string
	defer func() {
		m.rememberProjectTurn(text, answer, fileChanges)
		if turnErr != nil && len(fileChanges) > 0 && ctx.Err() == nil {
			turnErr = fmt.Errorf("本轮已有 %d 项本机文件操作完成，后续未完成：%w", len(fileChanges), turnErr)
		}
	}()

	var plan string
	if planner != nil {
		m.setStatus(ctx, "正在请求网页模型规划…")
		var err error
		plan, err = requestWebPlan(ctx, planner, model, text, options)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if len(options.Files) != 0 {
				return fmt.Errorf("网页模型未能分析已上传的附件：%w", err)
			}
			message := "网页规划暂时不可用，DeepSeek 将直接处理本轮任务。"
			if errors.Is(err, webchat.ErrSignIn) {
				m.mu.Lock()
				tokenErr := m.expireWebLocked()
				m.mu.Unlock()
				message = "网页登录已失效，DeepSeek 将直接处理本轮任务。"
				if tokenErr != nil {
					message += " " + tokenErr.Error()
				}
			}
			m.addText(ctx, message+"\n\n")
		} else {
			m.addText(ctx, "**网页规划**\n\n"+plan+"\n\n**执行结果**\n\n")
		}
	}

	m.setStatus(ctx, "正在检查桌面 MCP…")
	link := m.prepareMCP(ctx, workspace)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	m.mu.Lock()
	todos, history, mcpView := slices.Clone(m.todos), slices.Clone(m.history), m.view.MCP
	m.mu.Unlock()

	system := projectContext(workspace, todos) +
		"网页规划仅供参考。根据用户请求和本机工具结果执行，独立确认路径与条件。每次最多调用三个独立工具，先完成读取再修改或执行命令。\n" +
		"本机系统：" + runtime.GOOS + "。run_command 直接启动程序，按数组传入参数。"
	if runtime.GOOS == "windows" {
		system += "Windows 内置命令或 .cmd 文件可通过 cmd.exe /d /c 调用，PowerShell 命令可通过 powershell.exe -NoProfile -Command 调用。"
	}
	tools := slices.Clone(deepSeekProjectTools)
	if link != nil {
		for _, tool := range link.tools {
			if slices.Contains(mcpView.Tools, tool.Name) {
				tools = append(tools, deepSeekToolDefinition(tool.Name, tool.Description, string(mcpModelSchema(tool))))
			}
		}
		system += "\n调用协同工具时使用真实设备、项目和作业 ID。仅在用户明确要求提交同步或发送时提交。"
		if len(mcpView.Jobs) > 0 {
			data, _ := json.Marshal(mcpView.Jobs)
			system += "\n当前会话已记录的协同作业：" + string(data)
		}
	} else if mcpView.Detail != "" {
		system += "\n桌面协同工具状态：" + mcpView.Detail
	}

	prompt := projectStartPrompt(text, history)
	if plan != "" {
		prompt += "\n\n网页规划与附件分析（参考资料）：\n" + plan
	}
	messages := []deepSeekMessage{{Role: "system", Content: system}, {Role: "user", Content: prompt}}
	seenChanges := make(map[string]bool)
	callsUsed := 0
	for step := 1; step <= maxProjectRequests; step++ {
		final := step == maxProjectRequests || callsUsed >= maxProjectTools
		m.setStatus(ctx, fmt.Sprintf("正在请求 DeepSeek 执行（第 %d/%d 次）…", step, maxProjectRequests))
		reply, err := executor.complete(ctx, messages, tools, final)
		if err != nil {
			return fmt.Errorf("DeepSeek 第 %d 次执行请求失败：%w", step, err)
		}
		if len(reply.ToolCalls) == 0 {
			answer = reply.Content
			m.addText(ctx, answer)
			return nil
		}
		if final {
			break
		}
		messages = append(messages, reply)
		for i, call := range reply.ToolCalls {
			if err := ctx.Err(); err != nil {
				return err
			}
			message := deepSeekMessage{Role: "tool", ToolCallID: call.ID}
			if i >= maxToolBatch || callsUsed >= maxProjectTools {
				message.Content = "本次工具额度已用完，请根据已有结果继续。"
			} else {
				callsUsed++
				result, err := m.executeDeepSeekCall(ctx, workspace, tools, link, call, seenChanges)
				if result.Changed {
					fileChanges = append(fileChanges, result.Summary)
				}
				if err == nil && result.Waiting != "" {
					answer = result.Waiting
					m.addText(ctx, answer)
					return nil
				}
				message.Content = deepSeekToolOutput(result, err)
			}
			messages = append(messages, message)
		}
	}
	return errors.New("本轮已达到 DeepSeek 执行请求上限，请分段继续")
}

func (m *Manager) executeDeepSeekCall(ctx context.Context, workspace Workspace, tools []deepSeekTool, link *desktopMCP, call deepSeekCall, seen map[string]bool) (toolResult, error) {
	name, arguments := call.Function.Name, call.Function.Arguments
	if !slices.ContainsFunc(tools, func(tool deepSeekTool) bool { return tool.Function.Name == name }) {
		return toolResult{}, errors.New("当前项目没有这个工具")
	}
	var args map[string]json.RawMessage
	if json.Unmarshal([]byte(arguments), &args) != nil || args == nil {
		return toolResult{}, errors.New("工具参数需要有效的 JSON 对象")
	}
	canonical, _ := json.Marshal(args)
	key := name + " " + string(canonical)
	if seen[key] {
		return toolResult{}, errors.New("该操作已处理，请使用前一次的结果")
	}

	trace := m.startProjectTool(ctx, name, arguments)
	var result toolResult
	var err error
	if name == "run_command" {
		result, err = m.toolRunCommand(ctx, workspace, canonical)
	} else {
		result, err = m.executeTool(ctx, workspace, webchat.Capabilities{}, name, canonical)
	}
	m.finishProjectTool(ctx, trace, result, err)
	if (err == nil && (name == "write" || name == "edit" || (link != nil && link.mutates(name)))) ||
		(name == "run_command" && result.Target != "") {
		seen[key] = true
	}
	return result, err
}

func requestWebPlan(ctx context.Context, planner webChat, model, text string, options webchat.TurnOptions) (string, error) {
	request, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	session, err := planner.NewConversation(request, model)
	if err != nil {
		return "", err
	}
	reply, err := readProjectReply(request, planner, session,
		"你是 GeneralStore 的规划模型。根据用户任务和用户显式上传的附件，给出简洁的实施步骤和必要的验证。不了解项目内容时说明需检查的事项。不要发起工具调用，也不要声称完成了本机操作。", text, options)
	if err != nil {
		return "", err
	}
	_, plan, calls, err := parseProjectReply(reply)
	if err != nil {
		return "", err
	}
	if len(calls) != 0 {
		return "", errors.New("网页模型返回了工具指令")
	}
	return truncatePreview(strings.TrimSpace(plan), 12<<10), nil
}

func deepSeekToolOutput(result toolResult, err error) string {
	if err != nil {
		return truncatePreview(err.Error()+"\n"+result.Output, maxToolResultBytes)
	}
	if len(result.StructuredOutput) > 0 && len(result.StructuredOutput) <= maxToolResultBytes {
		return string(result.StructuredOutput)
	}
	return truncatePreview(result.Summary+"\n"+result.Output, maxToolResultBytes)
}
