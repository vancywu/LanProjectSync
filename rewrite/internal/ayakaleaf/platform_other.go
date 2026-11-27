//go:build !windows

package ayakaleaf

import (
	"context"
	"errors"
)

func platformSupported(context.Context) error { return ErrUnsupported }

func discoverDistro(context.Context) (string, error) {
	return "", ErrUnsupported
}

func appDistroPresent(context.Context, string) (bool, error) { return false, ErrUnsupported }

func ensureAppDistro(context.Context, string, func(string)) (string, error) {
	return "", ErrUnsupported
}

func uninstallOwnedDistro(context.Context, string, bool) error { return ErrUnsupported }

func (*Manager) exportAyakaleafProjects(context.Context) (string, error) {
	return "", ErrUnsupported
}

func startDistroKeepAlive(context.Context, string) (*distroKeepAlive, error) {
	return nil, ErrUnsupported
}

func terminateDistroRuntime(context.Context, string) error { return ErrUnsupported }

func distroRunning(context.Context, string) (bool, error) { return false, ErrUnsupported }

func runWSL(context.Context, string, string) (string, error) {
	return "", errors.New("Ayakaleaf Toolkit WSL 集成目前仅支持 Windows")
}
