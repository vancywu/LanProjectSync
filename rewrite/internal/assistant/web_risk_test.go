package assistant

import (
	"errors"
	"testing"
	"time"
)

func TestClassifyWebRisk(t *testing.T) {
	cases := []struct {
		body string
		want string
	}{
		{"请完成验证后继续", webPageCaptcha},
		{"请求过于频繁，请稍后再试", webPageRate},
		{"账号访问受限", webPageAccount},
		{"服务繁忙，请稍后", webPageService},
		{"无法访问此网站", webPageOffline},
		{"这是一段讲解验证码算法的正常回答", ""},
		{"正常对话内容", ""},
	}
	for _, test := range cases {
		if got := classifyWebRisk(test.body).Kind; got != test.want {
			t.Fatalf("classifyWebRisk(%q) = %q, want %q", test.body, got, test.want)
		}
	}
}

func TestClassifyWebPageFallsBackToLogin(t *testing.T) {
	state, _ := classifyWebPage(false, "")
	if state != webPageLogin {
		t.Fatalf("no input should be login, got %q", state)
	}
	state, _ = classifyWebPage(true, "正常页面")
	if state != webPageReady {
		t.Fatalf("input + normal body should be ready, got %q", state)
	}
}

func TestPacerQuota(t *testing.T) {
	pacer := newWebPacer(webPacingConfig{MinDelaySeconds: 1, MaxDelaySeconds: 1, HourlyLimit: 1, DailyLimit: 10})
	if wait, err := pacer.Delay(0); err != nil || wait != 0 {
		t.Fatalf("first send should be immediate: wait=%v err=%v", wait, err)
	}
	pacer.Consume()
	if _, err := pacer.Delay(0); err == nil {
		t.Fatal("hourly quota was not enforced")
	} else {
		var quota *webQuotaError
		if !errors.As(err, &quota) {
			t.Fatalf("expected webQuotaError, got %T", err)
		}
	}
}

func TestPacerDoneAddsDelay(t *testing.T) {
	pacer := newWebPacer(webPacingConfig{MinDelaySeconds: 1, MaxDelaySeconds: 1, HourlyLimit: 10, DailyLimit: 10})
	pacer.Consume()
	pacer.Done(0)
	wait, err := pacer.Delay(0)
	if err != nil {
		t.Fatal(err)
	}
	if wait < time.Second || wait > 2*time.Second {
		t.Fatalf("unexpected pacing wait: %v", wait)
	}
}

func TestPacerFailBacksOff(t *testing.T) {
	pacer := newWebPacer(webPacingConfig{MinDelaySeconds: 1, MaxDelaySeconds: 1, HourlyLimit: 10, DailyLimit: 10})
	pacer.Consume()
	pacer.Fail()
	wait, err := pacer.Delay(0)
	if err != nil {
		t.Fatal(err)
	}
	if wait < 25*time.Second {
		t.Fatalf("failure did not add backoff: %v", wait)
	}
}

func TestSameWebThread(t *testing.T) {
	a := "https://chat.deepseek.com/a/chat/s/abc-123"
	b := "https://chat.deepseek.com/a/chat/s/abc-123?from=history"
	c := "https://chat.deepseek.com/a/chat/s/other"
	if !sameWebThread(a, b) {
		t.Fatal("same thread id should match even with a query string")
	}
	if sameWebThread(a, c) {
		t.Fatal("different thread ids must not match")
	}
	if !sameWebThread(a, "") {
		t.Fatal("empty expectation should not force navigation")
	}
}
