package assistant

import (
	"fmt"
	"strings"
)

type contextResult struct {
	Messages []Message
	Dropped  []Message
	Used     int
}

func estimateTokens(text string) int {
	if text == "" {
		return 0
	}
	// A conservative mixture for Chinese and ASCII. It is only a budget
	// signal; the provider remains the source of truth for actual usage.
	runes := len([]rune(text))
	bytes := len(text)
	tokens := runes
	if bytes/3 > tokens {
		tokens = bytes / 3
	}
	return tokens
}

func estimateMessages(messages []Message) int {
	total := 0
	for _, msg := range messages {
		total += 4 + estimateTokens(msg.Content)
		for _, call := range msg.ToolCalls {
			total += estimateTokens(call.Name) + estimateTokens(call.Arguments) + 8
		}
	}
	return total
}

const compactedToolPrefix = "…（较早的工具输出已压缩，原始内容过长；以下是摘要）\n"

func trimContext(messages []Message, system string, budget int) contextResult {
	if budget < 8000 {
		budget = 48000
	}
	target := int(float64(budget) * 0.72)
	hard := budget
	copied := cloneMessages(messages)
	used := estimateTokens(system) + estimateMessages(copied)
	if used <= target {
		return contextResult{Messages: copied, Used: used}
	}
	// First trim old tool results. Recent results stay intact so the model can
	// finish the current step without losing the evidence it just gathered.
	keepRecent := 8
	if len(copied) < keepRecent {
		keepRecent = len(copied)
	}
	for i := 0; i < len(copied)-keepRecent; i++ {
		msg := &copied[i]
		if msg.Role != RoleTool || len(msg.Content) <= 1200 {
			continue
		}
		r := []rune(msg.Content)
		head := 500
		if len(r) < head {
			head = len(r)
		}
		msg.Content = compactedToolPrefix + string(r[:head]) + fmt.Sprintf("\n…（原 %d 字符）", len(r))
	}
	used = estimateTokens(system) + estimateMessages(copied)
	if used <= target {
		return contextResult{Messages: copied, Used: used}
	}
	// Cut only at a user-message boundary. Cutting through an assistant
	// tool-call / tool-result pair produces an invalid provider request.
	cut := -1
	for i := 1; i < len(copied); i++ {
		if copied[i].Role != RoleUser {
			continue
		}
		candidate := estimateTokens(system) + estimateMessages(copied[i:])
		if candidate <= target {
			cut = i
			break
		}
	}
	if cut < 0 {
		// No clean turn boundary fits. Keep the last user turn and hard-trim
		// oversized tool results; the provider may still reject a giant single
		// turn, which is surfaced to the user instead of silently dropping it.
		lastUser := -1
		for i := len(copied) - 1; i >= 0; i-- {
			if copied[i].Role == RoleUser {
				lastUser = i
				break
			}
		}
		if lastUser > 0 {
			cut = lastUser
		}
	}
	if cut > 0 {
		dropped := append([]Message(nil), copied[:cut]...)
		copied = append([]Message(nil), copied[cut:]...)
		used = estimateTokens(system) + estimateMessages(copied)
		if used > hard {
			// Last resort: clamp the largest tool messages. This keeps the
			// request syntactically valid while making the overflow visible in
			// the UI as compacted context.
			for i := range copied {
				if copied[i].Role == RoleTool && len(copied[i].Content) > 1000 {
					r := []rune(copied[i].Content)
					copied[i].Content = string(r[:800]) + "\n…（超出上下文预算，已截断）"
				}
			}
			used = estimateTokens(system) + estimateMessages(copied)
		}
		return contextResult{Messages: copied, Dropped: dropped, Used: used}
	}
	// A single oversized turn has no clean boundary. Truncate its tool results
	// so the request stays under the provider limit instead of failing with an
	// opaque 400.
	for i := range copied {
		if copied[i].Role == RoleTool && len(copied[i].Content) > 1000 {
			r := []rune(copied[i].Content)
			copied[i].Content = string(r[:800]) + "\n…（超出上下文预算，已截断）"
		}
	}
	used = estimateTokens(system) + estimateMessages(copied)
	return contextResult{Messages: copied, Used: used}
}

func cloneMessages(messages []Message) []Message {
	out := make([]Message, len(messages))
	for i, msg := range messages {
		out[i] = msg
		if len(msg.ToolCalls) > 0 {
			out[i].ToolCalls = append([]ToolCall(nil), msg.ToolCalls...)
		}
	}
	return out
}

func transcriptForSummary(messages []Message, limit int) string {
	var b strings.Builder
	for _, msg := range messages {
		switch msg.Role {
		case RoleUser:
			b.WriteString("用户：")
			b.WriteString(truncateText(msg.Content, 3000))
		case RoleAssistant:
			if strings.TrimSpace(msg.Content) != "" {
				b.WriteString("\n助手：")
				b.WriteString(truncateText(msg.Content, 3000))
			}
			for _, call := range msg.ToolCalls {
				b.WriteString("\n助手调用工具：")
				b.WriteString(call.Name)
				b.WriteString(" ")
				b.WriteString(truncateText(call.Arguments, 1000))
			}
		case RoleTool:
			b.WriteString("\n工具结果（")
			b.WriteString(msg.Name)
			b.WriteString("）：")
			b.WriteString(truncateText(msg.Content, 1600))
		}
		b.WriteString("\n")
		if b.Len() >= limit {
			break
		}
	}
	text := b.String()
	if len([]rune(text)) > limit {
		text = string([]rune(text)[:limit]) + "\n…（更早内容已省略）"
	}
	return text
}
