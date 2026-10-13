//go:build windows

package terminal

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	"github.com/UserExistsError/conpty"
	"golang.org/x/sys/windows"
)

func Supported() bool { return conpty.IsConPtyAvailable() }

type windowsConsole struct {
	*conpty.ConPty
	job  windows.Handle
	once sync.Once
}

func (c *windowsConsole) Close() error {
	var err error
	c.once.Do(func() { windows.TerminateJobObject(c.job, 1); err = c.ConPty.Close(); windows.CloseHandle(c.job) })
	return err
}
func (c *windowsConsole) Wait(ctx context.Context) (uint32, error) { return c.ConPty.Wait(ctx) }
func startConsole(shell, cwd string, cols, rows int) (console, error) {
	if !Supported() {
		return nil, errors.New("需要 Windows 10 1809 或更新版本")
	}
	// Resolve system binaries explicitly, never via the project directory or PATH.
	system := os.Getenv("SystemRoot")
	if system == "" {
		system = `C:\Windows`
	}
	executable := filepath.Join(system, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	args := " -NoLogo -NoExit"
	if shell == "cmd" {
		executable = filepath.Join(system, "System32", "cmd.exe")
		args = " /Q"
	}
	if strings.Contains(executable, `"`) {
		return nil, errors.New("系统路径无效")
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(job)
		return nil, err
	}
	pty, err := conpty.Start(`"`+executable+`"`+args, conpty.ConPtyDimensions(cols, rows), conpty.ConPtyWorkDir(cwd), conpty.ConPtyEnv(os.Environ()))
	if err != nil {
		windows.CloseHandle(job)
		return nil, fmt.Errorf("启动终端失败：%w", err)
	}
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pty.Pid()))
	if err == nil {
		err = windows.AssignProcessToJobObject(job, process)
		windows.CloseHandle(process)
	}
	if err != nil {
		pty.Close()
		windows.CloseHandle(job)
		return nil, fmt.Errorf("无法托管终端进程：%w", err)
	}
	return &windowsConsole{ConPty: pty, job: job}, nil
}
func protect(raw []byte) ([]byte, error)   { return crypt(raw, true) }
func unprotect(raw []byte) ([]byte, error) { return crypt(raw, false) }
func crypt(raw []byte, encrypt bool) ([]byte, error) {
	if len(raw) == 0 {
		return nil, errors.New("终端凭据无效")
	}
	in := windows.DataBlob{Size: uint32(len(raw)), Data: &raw[0]}
	var out windows.DataBlob
	var err error
	if encrypt {
		err = windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...), nil
}
