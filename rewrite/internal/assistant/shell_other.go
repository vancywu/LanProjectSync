//go:build !windows

package assistant

import (
	"context"
	"errors"
)

func runPowerShell(context.Context, string, string, int) (string, error) {
	return "", errors.New("PowerShell 工具仅支持 Windows")
}
