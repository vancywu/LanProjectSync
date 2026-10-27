//go:build !windows

package assistant

import "errors"

func findChatBrowser() (string, error) {
	return "", errors.New("网页版会话目前只支持 Windows 上的 Edge 或 Chrome")
}

func browserName(path string) string { return path }

func startChatBrowser(binary, profileDir string, port int) error {
	return errors.New("网页版会话目前只支持 Windows")
}
