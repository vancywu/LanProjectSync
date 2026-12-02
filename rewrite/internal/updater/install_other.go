//go:build !windows && !darwin

package updater

import "errors"

func LaunchInstall(string, string, string, int, ...string) error {
	return errors.New("自动替换目前仅支持 Windows")
}
func RunInstallHelper(string, ...string) error {
	return errors.New("自动替换目前仅支持 Windows")
}
