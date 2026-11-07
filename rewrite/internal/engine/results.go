package engine

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strings"
)

// ActionResult describes the final outcome of one plan action. Only non-ok
// entries are carried on the wire; the initiator treats every action absent
// from the list as successful (or not run, when the job did not complete).
type ActionResult struct {
	Path    string `json:"path"`
	Op      string `json:"op"`
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
}

const (
	ResultOK      = "ok"
	ResultFailed  = "failed"
	ResultSkipped = "skipped"
	ResultNotRun  = "notrun"
)

// ResultCounts summarizes a result list for the lightweight job view.
type ResultCounts struct {
	OK      int `json:"ok"`
	Failed  int `json:"failed"`
	Skipped int `json:"skipped"`
	NotRun  int `json:"not_run"`
}

func CountResults(results []ActionResult, total int, complete bool) ResultCounts {
	counts := ResultCounts{}
	failed := 0
	skipped := 0
	for _, result := range results {
		switch result.State {
		case ResultFailed:
			failed++
		case ResultSkipped:
			skipped++
		}
	}
	counts.Failed = failed
	counts.Skipped = skipped
	if !complete {
		counts.NotRun = total - failed - skipped
		if counts.NotRun < 0 {
			counts.NotRun = 0
		}
	}
	counts.OK = total - failed - skipped - counts.NotRun
	if counts.OK < 0 {
		counts.OK = 0
	}
	return counts
}

func fatalTransferError(err error, ctx context.Context) bool {
	if err == nil {
		return false
	}
	if ctx != nil && ctx.Err() != nil {
		return true
	}
	if errors.Is(err, ErrCancelled) || errors.Is(err, context.Canceled) || errors.Is(err, ErrPairingRequired) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var networkErr net.Error
	if errors.As(err, &networkErr) {
		return true
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "连接或传输中断") || strings.Contains(message, "设备证书已变化") || strings.Contains(message, "对端响应校验失败")
}

// filterTransferPlan drops copy actions whose bytes never reached the stage.
// Non-copy actions still apply so deletes and directories keep the same
// semantics; NoBulk prevents a subtree swap from treating a missing stage file
// as an intentional mirror delete.
func filterTransferPlan(p Plan, skip map[string]bool) Plan {
	out := p
	out.Actions = make([]Action, 0, len(p.Actions))
	for _, action := range p.Actions {
		if action.Op == "copy" && skip[action.Path] {
			continue
		}
		out.Actions = append(out.Actions, action)
	}
	out.NoBulk = true
	return out
}

// encodeSkippedCopies stores failed copy actions as a compact bitmap in plan
// order. A list of paths can exceed the request limit for large projects even
// when only a small amount of per-file result data is needed.
func encodeSkippedCopies(plan Plan, skip map[string]bool) (int, string) {
	count := 0
	for _, action := range plan.Actions {
		if action.Op == "copy" {
			count++
		}
	}
	bits := make([]byte, (count+7)/8)
	index := 0
	for _, action := range plan.Actions {
		if action.Op != "copy" {
			continue
		}
		if skip[action.Path] {
			bits[index/8] |= 1 << uint(index%8)
		}
		index++
	}
	return count, base64.RawStdEncoding.EncodeToString(bits)
}

// decodeSkippedCopies validates the bitmap against the receiver's approved
// plan before producing the skipped paths used by the existing apply path.
func decodeSkippedCopies(plan Plan, count int, encoded string) ([]string, error) {
	if count < 0 {
		return nil, fmt.Errorf("跳过文件清单无效")
	}
	actualCount := 0
	for _, action := range plan.Actions {
		if action.Op == "copy" {
			actualCount++
		}
	}
	if count != actualCount {
		return nil, fmt.Errorf("跳过文件清单与已批准计划不一致")
	}
	bits, err := base64.RawStdEncoding.DecodeString(encoded)
	if err != nil || len(bits) != (count+7)/8 {
		return nil, fmt.Errorf("跳过文件清单无效")
	}
	if count%8 != 0 && len(bits) > 0 {
		validMask := byte((1 << uint(count%8)) - 1)
		if bits[len(bits)-1]&^validMask != 0 {
			return nil, fmt.Errorf("跳过文件清单无效")
		}
	}
	paths := make([]string, 0)
	index := 0
	for _, action := range plan.Actions {
		if action.Op != "copy" {
			continue
		}
		if bits[index/8]&(1<<uint(index%8)) != 0 {
			paths = append(paths, action.Path)
		}
		index++
	}
	return paths, nil
}

func mergeApplyResults(base map[string]ActionResult, failures []ApplyFailure) map[string]ActionResult {
	out := make(map[string]ActionResult, len(base)+len(failures))
	for path, result := range base {
		out[path] = result
	}
	for _, failure := range failures {
		state := ResultFailed
		if failure.Changed {
			state = ResultSkipped
		}
		out[failure.Path] = ActionResult{Path: failure.Path, Op: failure.Op, State: state, Message: failure.Error}
	}
	return out
}

func mergeResultLists(base map[string]ActionResult, wire []ActionResult) []ActionResult {
	out := make(map[string]ActionResult, len(base)+len(wire))
	for _, result := range wire {
		out[result.Path] = result
	}
	for path, result := range base {
		out[path] = result
	}
	return nonOKResults(out)
}

func nonOKResults(results map[string]ActionResult) []ActionResult {
	out := make([]ActionResult, 0, len(results))
	for _, result := range results {
		if result.State == ResultOK || result.State == "" {
			continue
		}
		out = append(out, result)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}
