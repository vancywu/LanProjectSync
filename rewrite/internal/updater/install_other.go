//go:build !windows

package updater

import "errors"

func LaunchInstall(string, string, string, int) error {
	return errors.New("自动替换目前仅支持 Windows")
}
func RunInstallHelper(string) error { return errors.New("自动替换目前仅支持 Windows") }
