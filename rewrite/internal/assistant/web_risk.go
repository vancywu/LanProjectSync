package assistant

import (
	"strings"
	"time"
)

const (
	webPageReady   = "ready"
	webPageLogin   = "login"
	webPageCaptcha = "captcha"
	webPageRate    = "rate"
	webPageAccount = "account"
	webPageService = "service"
	webPageOffline = "offline"
	webPageChanged = "changed"
)

type webRisk struct {
	Kind   string
	Reason string
}

var webRiskRules = []struct {
	kind    string
	reason  string
	needles []string
}{
	{webPageCaptcha, "DeepSeek 要求人机验证，请在浏览器中手动完成后重试", []string{"请完成验证", "人机验证", "安全验证", "captcha", "verify you are human"}},
	{webPageRate, "DeepSeek 提示发送过于频繁，已暂停发送", []string{"请求过于频繁", "操作频繁", "发送太频繁", "稍后再试", "too many requests", "rate limit"}},
	{webPageAccount, "DeepSeek 账号访问受限，请先确认账号状态", []string{"账号异常", "访问受限", "账号存在风险", "暂时无法使用"}},
	{webPageService, "DeepSeek 服务暂时不可用", []string{"服务繁忙", "系统繁忙", "服务器错误", "502 bad gateway", "503 service"}},
	{webPageOffline, "网络不可用，恢复后会自动继续", []string{"无法访问此网站", "err_connection", "网络已断开"}},
}

// classifyWebRisk looks for DeepSeek's risk / verification banners. The body
// is intentionally limited by the page script so a model answer that merely
// mentions 验证码 does not usually reach this classifier.
func classifyWebRisk(body string) webRisk {
	lower := strings.ToLower(body)
	for _, rule := range webRiskRules {
		for _, needle := range rule.needles {
			if strings.Contains(lower, strings.ToLower(needle)) {
				return webRisk{Kind: rule.kind, Reason: rule.reason}
			}
		}
	}
	return webRisk{}
}

func (r webRisk) retryAfter(now time.Time) int64 {
	switch r.Kind {
	case webPageRate, webPageCaptcha, webPageAccount:
		return now.Add(15 * time.Minute).Unix()
	case webPageService, webPageOffline:
		return now.Add(time.Minute).Unix()
	default:
		return 0
	}
}

func classifyWebPage(input bool, body string) (string, string) {
	if risk := classifyWebRisk(body); risk.Kind != "" {
		return risk.Kind, risk.Reason
	}
	if !input {
		return webPageLogin, "请在弹出的 Edge/Chrome 窗口中登录 DeepSeek，然后重试"
	}
	return webPageReady, "网页版已就绪"
}
