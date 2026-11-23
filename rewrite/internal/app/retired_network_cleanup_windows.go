//go:build windows

package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func cleanupRetiredNetworkAuth(data string, legacyDirs []string) []string {
	dirs := append([]string{data}, legacyDirs...)
	seen := make(map[string]struct{}, len(dirs))
	var messages []string
	var taskDirs []string
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		key := strings.ToLower(filepath.Clean(dir))
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		taskDirs = append(taskDirs, dir)

		for _, name := range []string{"network-auth.dat", "network-status.json"} {
			if err := os.Remove(filepath.Join(dir, name)); err != nil && !os.IsNotExist(err) {
				messages = append(messages, fmt.Sprintf("旧版网络认证数据未能清理：%s", name))
			}
		}
	}

	for _, dir := range taskDirs {
		key := strings.ToLower(filepath.Clean(dir))
		sum := sha256.Sum256([]byte(key))
		taskName := "LanProjectSync-Network-" + hex.EncodeToString(sum[:8])
		if runScheduledTaskCommand("/Query", "/TN", taskName) != nil {
			continue
		}
		if err := runScheduledTaskCommand("/Delete", "/TN", taskName, "/F"); err != nil {
			messages = append(messages, "旧版网络认证计划任务未能清理")
		}
	}
	return messages
}

func runScheduledTaskCommand(args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "schtasks.exe", args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Run()
}
