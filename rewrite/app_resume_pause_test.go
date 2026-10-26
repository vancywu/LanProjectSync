package main

import (
	"strings"
	"testing"
)

func TestPausedResumeErrorNamesTheResumingSide(t *testing.T) {
	push := pausedResumeError("push", "传输已暂停").Error()
	if !strings.Contains(push, "接收端") || strings.Contains(push, "发送端") {
		t.Fatalf("push pause message names the wrong side: %s", push)
	}
	pull := pausedResumeError("pull", "传输已暂停").Error()
	if !strings.Contains(pull, "发送端") || strings.Contains(pull, "接收端") {
		t.Fatalf("pull pause message names the wrong side: %s", pull)
	}
	detail := pausedResumeError("push", "自定义暂停原因").Error()
	if !strings.Contains(detail, "自定义暂停原因") {
		t.Fatalf("pause detail was dropped: %s", detail)
	}
}
