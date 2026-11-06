package ayakaleaf

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

func (m *Manager) latestRelease(ctx context.Context) (struct {
	Version string
	Release release
}, error) {
	var result struct {
		Version string
		Release release
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ReleaseAPI, nil)
	if err != nil {
		return result, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "LanProjectSync-Ayakaleaf-Manager")
	resp, err := m.client.Do(req)
	if err != nil {
		return result, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return result, fmt.Errorf("GitHub Releases 返回 HTTP %d", resp.StatusCode)
	}
	var r release
	if err = json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&r); err != nil {
		return result, fmt.Errorf("读取 Ayakaleaf Pro 发布信息失败：%w", err)
	}
	version := strings.TrimPrefix(r.TagName, "pro-v")
	if !versionPattern.MatchString(version) || r.Draft || r.Prerelease {
		return result, fmt.Errorf("上游最新发布标签格式不支持：%s", r.TagName)
	}
	parsedURL, parseErr := url.ParseRequestURI(r.HTMLURL)
	if parseErr != nil || parsedURL.Scheme != "https" || parsedURL.Host != "github.com" {
		return result, errors.New("上游发布链接无效")
	}
	result.Version = version
	result.Release = r
	return result, nil
}

func (m *Manager) urlReady(port int) bool {
	if port < 1 || port > 65535 {
		return false
	}
	client := &http.Client{Timeout: 1500 * time.Millisecond, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/login", port))
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 400
}

func (m *Manager) waitForReady(ctx context.Context, port int, timeout time.Duration) error {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		if m.urlReady(port) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return errors.New("等待超时")
		case <-ticker.C:
		}
	}
}

func (m *Manager) localURLs(port int) []string {
	out := []string{}
	interfaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addresses {
			ipnet, ok := addr.(*net.IPNet)
			if !ok || ipnet.IP.To4() == nil || ipnet.IP.IsLoopback() || ipnet.IP.IsLinkLocalUnicast() {
				continue
			}
			out = append(out, fmt.Sprintf("http://%s:%d/", ipnet.IP.To4().String(), port))
		}
	}
	sort.Strings(out)
	return out
}

func choosePort(preferred int) int {
	for port := preferred; port < preferred+128 && port <= 65535; port++ {
		listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			continue
		}
		_ = listener.Close()
		return port
	}
	return preferred
}

func parseFields(raw string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		key, value, ok := strings.Cut(line, "=")
		if ok {
			out[key] = value
		}
	}
	return out
}

func parsePort(raw string, fallback int) int {
	port, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || port < 1 || port > 65535 {
		return fallback
	}
	return port
}

func parseBackups(raw string) []Backup {
	out := []Backup{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		id := strings.TrimPrefix(line, "backup=")
		if backupPattern.MatchString(id) {
			out = append(out, Backup{ID: id})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out
}

func appendLimited(lines []string, line string, limit int) []string {
	lines = append(lines, line)
	if len(lines) > limit {
		lines = append([]string(nil), lines[len(lines)-limit:]...)
	}
	return lines
}

func tailLines(raw string, limit int) []string {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return nil
	}
	if len(lines) > limit {
		lines = lines[len(lines)-limit:]
	}
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimRight(line, "\r")
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

func isNewer(candidate, current string) bool {
	if !versionPattern.MatchString(candidate) || !versionPattern.MatchString(current) {
		return false
	}
	a, b := strings.Split(candidate, "."), strings.Split(current, ".")
	for i := 0; i < 3; i++ {
		av, _ := strconv.Atoi(a[i])
		bv, _ := strconv.Atoi(b[i])
		if av != bv {
			return av > bv
		}
	}
	return false
}

func backupID(kind string) string {
	return "ayakaleaf-" + time.Now().Format("20060102-150405") + "-" + kind + ".tar.gz"
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func friendlyWSLError(err error) string {
	text := err.Error()
	if strings.Contains(strings.ToLower(text), "access denied") || strings.Contains(text, "E_ACCESSDENIED") {
		return "Windows 当前环境无法访问 WSL2，请在桌面会话中运行杂货铺并确认已安装 WSL2"
	}
	return text
}
