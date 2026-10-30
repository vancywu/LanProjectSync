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

func runWSL(context.Context, string, string) (string, error) {
	return "", errors.New("Ayakaleaf Toolkit WSL 集成目前仅支持 Windows")
}
