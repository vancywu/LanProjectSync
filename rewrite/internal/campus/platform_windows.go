//go:build windows

package campus

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

func protect(raw []byte) ([]byte, error)   { return crypt(raw, true) }
func unprotect(raw []byte) ([]byte, error) { return crypt(raw, false) }
func crypt(raw []byte, encrypt bool) ([]byte, error) {
	if len(raw) == 0 {
		return nil, errors.New("网络凭据为空")
	}
	in := windows.DataBlob{Size: uint32(len(raw)), Data: &raw[0]}
	var out windows.DataBlob
	var e error
	if encrypt {
		e = windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		e = windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if e != nil {
		return nil, e
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...), nil
}
func replaceFile(from, to string) error {
	a, e := windows.UTF16PtrFromString(from)
	if e != nil {
		return e
	}
	b, e := windows.UTF16PtrFromString(to)
	if e != nil {
		return e
	}
	return windows.MoveFileEx(a, b, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}
func lockRun(data string) (func(), error) {
	name, _ := windows.UTF16PtrFromString("Local\\" + taskName(data))
	h, e := windows.CreateMutex(nil, true, name)
	if errors.Is(e, windows.ERROR_ALREADY_EXISTS) {
		if h != 0 {
			windows.CloseHandle(h)
		}
		return nil, errors.New("网络认证正在进行")
	}
	if e != nil {
		return nil, e
	}
	return func() { windows.ReleaseMutex(h); windows.CloseHandle(h) }, nil
}
func taskXML(executable, data, sid string, now time.Time) string {
	next := time.Date(now.Year(), now.Month(), now.Day(), 6, 5, 0, 0, now.Location())
	if !now.Before(next) {
		next = next.AddDate(0, 0, 1)
	}
	escape := func(s string) string { var b bytes.Buffer; _ = xml.EscapeText(&b, []byte(s)); return b.String() }
	// InteractiveToken uses the already logged-in account, no Windows password or
	// administrator privileges. StartWhenAvailable catches a missed wake/login.
	return `<?xml version="1.0" encoding="UTF-16"?><Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task"><RegistrationInfo><Description>邻同步校园网检查与认证，每天 06:05</Description></RegistrationInfo><Triggers><CalendarTrigger><StartBoundary>` + next.Format("2006-01-02T15:04:05") + `</StartBoundary><Enabled>true</Enabled><ScheduleByDay><DaysInterval>1</DaysInterval></ScheduleByDay></CalendarTrigger></Triggers><Principals><Principal id="Author"><UserId>` + escape(sid) + `</UserId><LogonType>InteractiveToken</LogonType><RunLevel>LeastPrivilege</RunLevel></Principal></Principals><Settings><MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy><DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries><StopIfGoingOnBatteries>false</StopIfGoingOnBatteries><AllowHardTerminate>true</AllowHardTerminate><StartWhenAvailable>true</StartWhenAvailable><RunOnlyIfNetworkAvailable>false</RunOnlyIfNetworkAvailable><WakeToRun>true</WakeToRun><Enabled>true</Enabled><ExecutionTimeLimit>PT10M</ExecutionTimeLimit></Settings><Actions Context="Author"><Exec><Command>` + escape(executable) + `</Command><Arguments>` + escape("--network-check --data "+quoteArg(data)) + `</Arguments><WorkingDirectory>` + escape(filepath.Dir(executable)) + `</WorkingDirectory></Exec></Actions></Task>`
}
func quoteArg(s string) string { return syscall.EscapeArg(s) }
func systemCommand(ctx context.Context, name string, args ...string) *exec.Cmd {
	system := os.Getenv("SystemRoot")
	if system == "" {
		system = `C:\Windows`
	}
	c := exec.CommandContext(ctx, filepath.Join(system, "System32", name), args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return c
}
func configureTask(data, exe string, enabled bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	name := taskName(data)
	if !enabled {
		if _, e := systemCommand(ctx, "schtasks.exe", "/Query", "/TN", name).CombinedOutput(); e != nil {
			return nil
		}
		if _, e := systemCommand(ctx, "schtasks.exe", "/Delete", "/TN", name, "/F").CombinedOutput(); e != nil {
			return errors.New("无法移除网络定时任务")
		}
		return nil
	}
	token := windows.GetCurrentProcessToken()
	user, e := token.GetTokenUser()
	if e != nil {
		return e
	}
	text := taskXML(exe, data, user.User.Sid.String(), time.Now())
	words := utf16.Encode([]rune(text))
	raw := make([]byte, 2+len(words)*2)
	raw[0] = 255
	raw[1] = 254
	for i, w := range words {
		binary.LittleEndian.PutUint16(raw[2+i*2:], w)
	}
	f, e := os.CreateTemp(data, ".network-task-*.xml")
	if e != nil {
		return e
	}
	nameXML := f.Name()
	defer os.Remove(nameXML)
	_, e = f.Write(raw)
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	if _, e = systemCommand(ctx, "schtasks.exe", "/Create", "/TN", name, "/XML", nameXML, "/F").CombinedOutput(); e != nil {
		return fmt.Errorf("无法保存 06:05 定时任务，请检查 Windows 任务计划服务")
	}
	return nil
}
func startCheck(exe, data string, show bool) error {
	mode := "--network-check-now"
	if show {
		mode = "--network-portal"
	}
	cmd := exec.Command(exe, mode, "--data", data)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if e := cmd.Start(); e != nil {
		return errors.New("无法启动网络认证")
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
