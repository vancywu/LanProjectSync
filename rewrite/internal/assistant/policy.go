package assistant

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

var dangerousCommand = regexp.MustCompile(`(?i)(^|[\s;|&])(format|diskpart|bcdedit|shutdown|restart-computer|stop-computer|cipher\s+/w|vssadmin\s+delete|wbadmin\s+delete|clear-disk|initialize-disk|remove-partition|remove-item\s+[^\r\n]*-recurse|del\s+/[sfq][^\r\n]*[a-z]:\\|rd\s+/s[^\r\n]*[a-z]:\\)`)

type approvalDecision struct {
	Allow    bool
	Remember bool
}

func (r *toolRuntime) riskOf(name string) string {
	for _, item := range r.specs() {
		if item.spec.Function.Name == name {
			return item.risk
		}
	}
	return ""
}

func (r *toolRuntime) dangerous(command string) (bool, string) {
	if !dangerousCommand.MatchString(command) {
		return false, ""
	}
	return true, "命令包含磁盘、分区、系统关机或递归删除等高风险操作"
}

func (m *Manager) approvalFor(run *runState, call ToolCall, risk string) (bool, string) {
	if risk == "" {
		return false, "未知工具：" + call.Name
	}
	if risk == RiskRead {
		return false, ""
	}
	m.mu.Lock()
	allowNetwork := m.cfg.AllowNetwork
	allowDangerous := m.cfg.AllowDangerous
	mode := m.cfg.ApprovalMode
	remembered := m.sessionAllow[call.Name]
	m.mu.Unlock()
	if mode == ApprovalReadonly {
		return false, "当前为只读模式，写文件、执行命令和访问网页均被拒绝"
	}
	if risk == RiskNetwork && !allowNetwork {
		return false, "网页读取未启用，请在助手设置中开启“允许读取公网网页”"
	}
	critical := false
	criticalReason := ""
	if risk == RiskCommand {
		args := map[string]any{}
		_ = json.Unmarshal([]byte(call.Arguments), &args)
		command := stringArg(args, "command")
		critical, criticalReason = m.tools().dangerous(command)
		if critical && !allowDangerous {
			return false, "命令被判定为高风险（" + criticalReason + "）。如确需执行，请先在助手设置中开启高风险操作，再单独确认"
		}
	}
	if remembered && !critical {
		return false, ""
	}
	if mode == ApprovalAuto && !critical {
		return false, ""
	}
	return true, ""
}

func (m *Manager) approvalReason(risk string, critical bool) string {
	switch {
	case risk == RiskCommand && critical:
		return "该命令包含高风险操作，执行前需要你明确确认。"
	case risk == RiskCommand:
		return "执行 PowerShell 会以当前用户权限运行，可能修改文件或系统设置。"
	case risk == RiskWrite:
		return "该操作会写入或覆盖工作区中的文件。"
	case risk == RiskNetwork:
		return "该操作会向公网地址发起请求，可能泄露工作区中的信息。"
	default:
		return "该操作需要你的确认。"
	}
}

func approvalSummary(call ToolCall) string {
	args := map[string]any{}
	_ = json.Unmarshal([]byte(call.Arguments), &args)
	switch call.Name {
	case "run_powershell":
		return truncateText(stringArg(args, "command"), 900)
	case "write_file":
		path := stringArg(args, "path")
		content := stringArg(args, "content")
		return fmt.Sprintf("%s（%d 字节）", path, len(content))
	case "http_get":
		return stringArg(args, "url")
	default:
		return truncateText(call.Arguments, 900)
	}
}

func truncateBytes(text string, limit int) string {
	if limit < 1 || len(text) <= limit {
		return text
	}
	cut := text[:limit]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut + "…"
}

func truncateText(text string, limit int) string {
	text = strings.TrimSpace(text)
	r := []rune(text)
	if len(r) <= limit {
		return text
	}
	return string(r[:limit]) + "…"
}
