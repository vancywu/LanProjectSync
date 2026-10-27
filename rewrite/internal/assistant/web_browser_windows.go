//go:build windows

package assistant

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func findChatBrowser() (string, error) {
	var edges, chromes []string
	for _, dir := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("LocalAppData")} {
		if dir == "" {
			continue
		}
		edges = append(edges, filepath.Join(dir, "Microsoft", "Edge", "Application", "msedge.exe"))
		chromes = append(chromes, filepath.Join(dir, "Google", "Chrome", "Application", "chrome.exe"))
	}
	for _, candidates := range [][]string{edges, chromes} {
		for _, candidate := range candidates {
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				return candidate, nil
			}
		}
	}
	for _, name := range []string{"msedge.exe", "chrome.exe"} {
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
	}
	return "", errors.New("未找到 Edge 或 Chrome，请先安装浏览器")
}

func browserName(path string) string {
	name := strings.ToLower(filepath.Base(path))
	if strings.Contains(name, "edge") {
		return "Microsoft Edge"
	}
	if strings.Contains(name, "chrome") {
		return "Google Chrome"
	}
	return filepath.Base(path)
}

func startChatBrowser(binary, profileDir string, port int) error {
	// Keep the dedicated window active even when the main app is in front.
	// Chromium otherwise throttles background tabs, which makes a streaming
	// reply look like it has stalled. These are the same switches a proven
	// CDP-based browser bridge uses for chat.deepseek.com.
	args := []string{
		fmt.Sprintf("--remote-debugging-port=%d", port),
		"--remote-allow-origins=*",
		"--user-data-dir=" + profileDir,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-popup-blocking",
		"--disable-background-timer-throttling",
		"--disable-backgrounding-occluded-windows",
		"--disable-renderer-backgrounding",
		"--disable-features=CalculateNativeWinOcclusion",
		"--disable-blink-features=AutomationControlled",
		"--test-type",
		"--app=https://chat.deepseek.com",
	}
	// Launch through PowerShell's Start-Process, like the working reference
	// bridge. A direct child process can inherit the app's console/job and be
	// terminated (or refuse to expose CDP) depending on how the app was
	// started. Start-Process gives the browser its own normal window and
	// returns immediately.
	quoted := make([]string, 0, len(args))
	for _, arg := range args {
		quoted = append(quoted, powershellQuote(arg))
	}
	script := fmt.Sprintf("Start-Process -FilePath %s -ArgumentList @(%s) -WindowStyle Normal",
		powershellQuote(binary), strings.Join(quoted, ","))
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", script)
	if output, err := cmd.CombinedOutput(); err != nil {
		message := strings.TrimSpace(string(output))
		if message == "" {
			message = err.Error()
		}
		return fmt.Errorf("启动浏览器失败：%s", message)
	}
	return nil
}

func powershellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}
