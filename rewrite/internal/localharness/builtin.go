package localharness

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
)

const toolMarker = "GENERALSTORE_TOOL_CALL"

var thoughtTagNames = []string{"think", "thinking", "thought", "reasoning", "analysis", "scratchpad", "draft"}

func isInvisibleLeading(r rune) bool {
	return unicode.IsSpace(r) || r == '\u200b' || r == '\u200c' || r == '\u200d' || r == '\u2060' || r == '\ufeff'
}

func trimLeadingInvisible(s string) string {
	return strings.TrimLeftFunc(s, isInvisibleLeading)
}

func couldBeThoughtOpening(s string) bool {
	if !strings.HasPrefix(s, "<") || strings.Contains(s, ">") {
		return false
	}
	lower := strings.ToLower(s[1:])
	if lower == "" {
		return true
	}
	for _, name := range thoughtTagNames {
		if strings.HasPrefix(name, lower) || strings.HasPrefix(lower, name) {
			return true
		}
	}
	return false
}

func consumeLeadingThought(s string) (tagBlock, rest string, closed, matched bool) {
	if !strings.HasPrefix(s, "<") {
		return "", s, true, false
	}
	gt := strings.IndexByte(s, '>')
	if gt < 0 {
		return "", s, true, false
	}
	openTag := s[1:gt]
	tagName, _, _ := strings.Cut(openTag, " ")
	tagName = strings.ToLower(strings.TrimSpace(tagName))
	isThought := false
	for _, candidate := range thoughtTagNames {
		if tagName == candidate {
			isThought = true
			break
		}
	}
	if !isThought {
		return "", s, true, false
	}
	closeMarker := "</" + tagName + ">"
	lowerBody := strings.ToLower(s[gt+1:])
	end := strings.Index(lowerBody, closeMarker)
	if end < 0 {
		return s, "", false, true
	}
	endPos := gt + 1 + end + len(closeMarker)
	normalized := "<think>" + strings.TrimSpace(s[gt+1:gt+1+end]) + "</think>"
	return normalized, trimLeadingInvisible(s[endPos:]), true, true
}

type parsedToolDecision struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

func parseProjectReply(reply string) (thought, answer string, calls []parsedToolDecision, err error) {
	text := trimLeadingInvisible(reply)
	var thoughts []string
	for {
		block, rest, closed, matched := consumeLeadingThought(text)
		if !matched {
			break
		}
		if !closed {
			return strings.Join(thoughts, "\n"), "", nil, errors.New("网页模型只返回了未结束的思考")
		}
		thoughts = append(thoughts, block)
		text = rest
	}
	thought = strings.Join(thoughts, "\n")
	if text == "" || couldBeThoughtOpening(text) {
		return thought, "", nil, errors.New("网页模型只返回了思考，未给出答案或工具指令")
	}
	payload, found := projectToolPayload(strings.TrimSpace(text))
	if !found {
		return thought, text, nil, nil
	}
	calls, err = decodeProjectCalls(payload)
	return thought, "", calls, err
}

func projectToolPayload(text string) (string, bool) {
	if inner, ok := unwrapToolFence(text); ok && strings.HasPrefix(strings.TrimSpace(inner), toolMarker) {
		text = inner
	}
	fenced := false
	for text != "" {
		line, rest, _ := strings.Cut(text, "\n")
		line = trimLeadingInvisible(line)
		if strings.HasPrefix(line, "```") {
			fenced = !fenced
		} else if !fenced {
			if payload, ok := payloadAfterMarker(line); ok {
				return strings.TrimSpace(payload + "\n" + rest), true
			}
		}
		text = rest
	}
	return "", false
}

func payloadAfterMarker(line string) (string, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(line), toolMarker)
	rest = strings.TrimSpace(rest)
	return rest, ok && (rest == "" || strings.HasPrefix(rest, "{") || strings.HasPrefix(rest, "["))
}

func unwrapToolFence(text string) (string, bool) {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "```") || !strings.HasSuffix(text, "\n```") {
		return text, false
	}
	_, body, _ := strings.Cut(text, "\n")
	return strings.TrimSpace(strings.TrimSuffix(body, "\n```")), true
}

func decodeProjectCalls(payload string) ([]parsedToolDecision, error) {
	var calls []parsedToolDecision
	for {
		payload, _ = unwrapToolFence(payload)
		decoder := json.NewDecoder(strings.NewReader(payload))
		var batch []parsedToolDecision
		if strings.HasPrefix(payload, "[") {
			if err := decoder.Decode(&batch); err != nil {
				return nil, fmt.Errorf("工具列表 JSON 无效：%w", err)
			}
		} else {
			var call parsedToolDecision
			if err := decoder.Decode(&call); err != nil {
				return nil, fmt.Errorf("工具指令 JSON 无效：%w", err)
			}
			batch = []parsedToolDecision{call}
		}
		if len(batch) == 0 || len(calls)+len(batch) > maxToolBatch {
			return nil, fmt.Errorf("一次工具请求应包含 1 至 %d 个操作", maxToolBatch)
		}
		for _, call := range batch {
			call, err := normalizeProjectCall(call)
			if err != nil {
				return nil, err
			}
			calls = append(calls, call)
		}
		payload = trimLeadingInvisible(payload[decoder.InputOffset():])
		if payload == "" {
			return calls, nil
		}
		line, rest, _ := strings.Cut(payload, "\n")
		first, ok := payloadAfterMarker(line)
		if !ok {
			return nil, errors.New("工具指令后有额外内容，请只返回工具协议与 JSON")
		}
		payload = strings.TrimSpace(first + "\n" + rest)
	}
}

func normalizeProjectCall(call parsedToolDecision) (parsedToolDecision, error) {
	call.Name = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(call.Name)), generalStoreToolPrefix)
	if call.Name == "" {
		return call, errors.New("工具指令缺少 name")
	}
	raw := call.Arguments
	if len(raw) > 0 && raw[0] == '"' {
		var text string
		if err := json.Unmarshal(raw, &text); err != nil {
			return call, fmt.Errorf("%s 的 arguments 无效：%w", call.Name, err)
		}
		raw = json.RawMessage(text)
	}
	args := make(map[string]json.RawMessage)
	if len(raw) > 0 && json.Unmarshal(raw, &args) != nil {
		return call, fmt.Errorf("%s 的 arguments 必须是 JSON 对象", call.Name)
	}
	if args == nil {
		args = make(map[string]json.RawMessage)
	}
	if call.Name == "read" || call.Name == "write" || call.Name == "edit" {
		for _, alias := range []string{"filePath", "path"} {
			if len(args["file_path"]) == 0 && len(args[alias]) != 0 {
				args["file_path"] = args[alias]
			}
			delete(args, alias)
		}
	}
	if call.Name == "edit" {
		for _, pair := range [][2]string{{"old_string", "oldString"}, {"new_string", "newString"}, {"replace_all", "replaceAll"}} {
			if len(args[pair[0]]) == 0 && len(args[pair[1]]) != 0 {
				args[pair[0]] = args[pair[1]]
			}
			delete(args, pair[1])
		}
	}
	if call.Name == "gs_sync_execute" || call.Name == "gs_send" {
		delete(args, "request_id")
	}
	call.Arguments, _ = json.Marshal(args)
	return call, nil
}
