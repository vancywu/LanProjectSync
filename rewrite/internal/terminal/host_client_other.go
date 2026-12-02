//go:build !windows && !darwin

package terminal

import (
	"errors"
	"time"
)

type hostedSession struct{ managedSession }

func (s *hostedSession) dispose() {}

func stageDirForBinary(string, string) (string, string, error) {
	return "", "", errors.New("此设备不支持独立终端宿主")
}

func discoverTermHostBinary() string { return "" }

func cleanupStaleTermHostDirs(string, map[string]bool) {}

func spawnHostedSession(string, string, string, View, string, func()) (managedSession, error) {
	return nil, errors.New("此设备不支持独立终端宿主")
}

func attachHostedSession(persistedSession, func()) (managedSession, error) {
	return nil, errors.New("此设备不支持独立终端宿主")
}

func RunHostFromStdin() error {
	return errors.New("此设备不支持独立终端宿主")
}

func hostRetentionCheck(time.Time, time.Time) bool { return false }
