//go:build darwin

package app

import (
	"fmt"
	"os/exec"
	"strings"
)

func StartupMessage(err error) {
	if err == nil {
		return
	}
	message := "无法启动\n\n" + err.Error()
	escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\r\n", `\n`, "\n", `\n`).Replace(message)
	script := fmt.Sprintf(`display alert "GeneralStore 无法启动" message "%s" as critical`, escaped)
	_ = exec.Command("osascript", "-e", script).Run()
}
