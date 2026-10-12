//go:build windows

package updater

import (
	"fmt"
	"os/exec"
	"os/user"
)

func SecurePrivate(path string) error {
	current, err := user.Current()
	if err != nil {
		return fmt.Errorf("无法限制私钥访问权限：%w", err)
	}
	cmd := exec.Command("icacls.exe", path, "/inheritance:r", "/grant:r", current.Username+":(F)")
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("无法将私钥权限限制为当前用户：%s", string(output))
	}
	return nil
}
