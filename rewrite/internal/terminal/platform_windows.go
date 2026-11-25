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

	"golang.org/x/sys/windows"

	"lanprojectsync/internal/terminal/conptyhost"
)

func Supported() bool { return conptyhost.IsConPtyAvailable() }

type windowsConsole struct {
	*conptyhost.ConPty
	job          windows.Handle
	mu           sync.Mutex
	closed       bool
	shutdownOnce sync.Once
	closeOnce    sync.Once
	shutdownErr  error
	closeErr     error
}

// Shutdown optionally kills the process tree and closes the pseudo-console.
// The underlying pipe handles remain open until the session reader and waiter
// have exited, so no native handle is closed during a pending ReadFile call.
func (c *windowsConsole) Resize(width, height int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("终端已关闭")
	}
	return c.ConPty.Resize(width, height)
}

func (c *windowsConsole) Shutdown(terminate bool) error {
	c.shutdownOnce.Do(func() {
		c.mu.Lock()
		c.closed = true
		if terminate {
			c.shutdownErr = windows.TerminateJobObject(c.job, 1)
		}
		c.ConPty.Shutdown()
		c.mu.Unlock()
	})
	return c.shutdownErr
}

func (c *windowsConsole) Close() error {
	c.closeOnce.Do(func() {
		_ = c.Shutdown(true)
		c.closeErr = c.ConPty.Close()
		if err := windows.CloseHandle(c.job); c.closeErr == nil {
			c.closeErr = err
		}
	})
	return c.closeErr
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
	pty, err := conptyhost.Start(`"`+executable+`"`+args,
		conptyhost.ConPtyDimensions(cols, rows),
		conptyhost.ConPtyWorkDir(cwd),
		conptyhost.ConPtyEnv(os.Environ()))
	if err != nil {
		return nil, fmt.Errorf("启动终端失败：%w", err)
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		_ = pty.Close()
		return nil, err
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err == nil {
		var process windows.Handle
		process, err = windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pty.Pid()))
		if err == nil {
			err = windows.AssignProcessToJobObject(job, process)
			_ = windows.CloseHandle(process)
		}
	}
	if err != nil {
		_ = pty.Close()
		_ = windows.CloseHandle(job)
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
