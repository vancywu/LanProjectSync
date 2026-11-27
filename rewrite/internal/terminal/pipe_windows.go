//go:build windows

package terminal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32DLL      = windows.NewLazySystemDLL("kernel32.dll")
	procWaitPipeW    = kernel32DLL.NewProc("WaitNamedPipeW")
	errServerStopped = errors.New("终端宿主服务已停止")
)

func currentUserPipeSecurityAttributes() (*windows.SecurityAttributes, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf("读取当前用户标识失败：%w", err)
	}
	sid := user.User.Sid.String()
	// Protected DACL granting Generic All only to the current user SID.
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;" + sid + ")")
	if err != nil {
		return nil, fmt.Errorf("构造管道权限描述符失败：%w", err)
	}
	return &windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: sd,
	}, nil
}

func createPipeServerInstance(pipeName string, sa *windows.SecurityAttributes) (windows.Handle, error) {
	namePtr, err := windows.UTF16PtrFromString(pipeName)
	if err != nil {
		return windows.InvalidHandle, err
	}
	openMode := uint32(windows.PIPE_ACCESS_DUPLEX | windows.FILE_FLAG_OVERLAPPED)
	pipeMode := uint32(windows.PIPE_TYPE_BYTE | windows.PIPE_READMODE_BYTE | windows.PIPE_WAIT | windows.PIPE_REJECT_REMOTE_CLIENTS)
	h, err := windows.CreateNamedPipe(
		namePtr,
		openMode,
		pipeMode,
		windows.PIPE_UNLIMITED_INSTANCES,
		64<<10,
		64<<10,
		5000,
		sa,
	)
	if err != nil {
		return windows.InvalidHandle, err
	}
	return h, nil
}

func connectPipeOverlapped(h windows.Handle, stopEvent windows.Handle) error {
	ioEvent, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(ioEvent)
	ov := windows.Overlapped{HEvent: ioEvent}
	err = windows.ConnectNamedPipe(h, &ov)
	if err == nil || errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
		return nil
	}
	if !errors.Is(err, windows.ERROR_IO_PENDING) {
		return err
	}
	waitHandles := []windows.Handle{ioEvent, stopEvent}
	event, waitErr := windows.WaitForMultipleObjects(waitHandles, false, windows.INFINITE)
	if waitErr != nil {
		_ = windows.CancelIoEx(h, &ov)
		var dummy uint32
		_ = windows.GetOverlappedResult(h, &ov, &dummy, true)
		return waitErr
	}
	if event == windows.WAIT_OBJECT_0+1 {
		_ = windows.CancelIoEx(h, &ov)
		var dummy uint32
		if resErr := windows.GetOverlappedResult(h, &ov, &dummy, true); resErr == nil {
			// Connected just as stop signaled; let loop check stopping.
			return nil
		}
		return errServerStopped
	}
	if event != windows.WAIT_OBJECT_0 {
		_ = windows.CancelIoEx(h, &ov)
		var dummy uint32
		_ = windows.GetOverlappedResult(h, &ov, &dummy, true)
		return fmt.Errorf("等待管道连接状态异常: 0x%x", event)
	}
	var dummy uint32
	return windows.GetOverlappedResult(h, &ov, &dummy, true)
}

func waitNamedPipe(pipeNamePtr *uint16, timeoutMs uint32) {
	if procWaitPipeW.Find() == nil {
		_, _, _ = procWaitPipeW.Call(uintptr(unsafe.Pointer(pipeNamePtr)), uintptr(timeoutMs))
	}
}

func dialPipe(ctx context.Context, pipeName string, waitForStartup bool) (windows.Handle, error) {
	namePtr, err := windows.UTF16PtrFromString(pipeName)
	if err != nil {
		return windows.InvalidHandle, err
	}
	for {
		if err := ctx.Err(); err != nil {
			return windows.InvalidHandle, err
		}
		h, err := windows.CreateFile(
			namePtr,
			windows.GENERIC_READ|windows.GENERIC_WRITE,
			0,
			nil,
			windows.OPEN_EXISTING,
			windows.FILE_FLAG_OVERLAPPED,
			0,
		)
		if err == nil {
			return h, nil
		}
		if errors.Is(err, windows.ERROR_PIPE_BUSY) {
			waitNamedPipe(namePtr, 25)
			continue
		}
		if waitForStartup && errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			timer := time.NewTimer(20 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return windows.InvalidHandle, ctx.Err()
			case <-timer.C:
			}
			continue
		}
		return windows.InvalidHandle, err
	}
}

type overlappedPipeIO struct {
	ctx         context.Context
	h           windows.Handle
	ioEvent     windows.Handle
	cancelEvent windows.Handle
}

func newOverlappedPipeIO(ctx context.Context, h windows.Handle) (*overlappedPipeIO, func(), error) {
	ioEvent, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, nil, err
	}
	cancelEvent, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(ioEvent)
		return nil, nil, err
	}
	stopAfter := context.AfterFunc(ctx, func() {
		_ = windows.SetEvent(cancelEvent)
	})
	cleanup := func() {
		stopAfter()
		_ = windows.CloseHandle(cancelEvent)
		_ = windows.CloseHandle(ioEvent)
	}
	return &overlappedPipeIO{
		ctx:         ctx,
		h:           h,
		ioEvent:     ioEvent,
		cancelEvent: cancelEvent,
	}, cleanup, nil
}

func (p *overlappedPipeIO) waitAndComplete(ov *windows.Overlapped, opErr error) (int, error) {
	var transferred uint32
	if opErr == nil {
		if err := windows.GetOverlappedResult(p.h, ov, &transferred, false); err != nil {
			return int(transferred), err
		}
		return int(transferred), nil
	}
	if !errors.Is(opErr, windows.ERROR_IO_PENDING) {
		return 0, opErr
	}
	handles := []windows.Handle{p.ioEvent, p.cancelEvent}
	event, waitErr := windows.WaitForMultipleObjects(handles, false, windows.INFINITE)
	if waitErr != nil {
		_ = windows.CancelIoEx(p.h, ov)
		_ = windows.GetOverlappedResult(p.h, ov, &transferred, true)
		return 0, waitErr
	}
	if event == windows.WAIT_OBJECT_0+1 {
		_ = windows.CancelIoEx(p.h, ov)
		if resErr := windows.GetOverlappedResult(p.h, ov, &transferred, true); resErr == nil {
			return int(transferred), nil
		}
		return 0, p.ctx.Err()
	}
	if event != windows.WAIT_OBJECT_0 {
		_ = windows.CancelIoEx(p.h, ov)
		_ = windows.GetOverlappedResult(p.h, ov, &transferred, true)
		return 0, fmt.Errorf("管道读写等待异常: 0x%x", event)
	}
	if err := windows.GetOverlappedResult(p.h, ov, &transferred, true); err != nil {
		return int(transferred), err
	}
	return int(transferred), nil
}

func (p *overlappedPipeIO) Read(buf []byte) (int, error) {
	if err := p.ctx.Err(); err != nil {
		return 0, err
	}
	if err := windows.ResetEvent(p.ioEvent); err != nil {
		return 0, err
	}
	var numBytes uint32
	ov := windows.Overlapped{HEvent: p.ioEvent}
	err := windows.ReadFile(p.h, buf, &numBytes, &ov)
	n, err := p.waitAndComplete(&ov, err)
	if errors.Is(err, windows.ERROR_BROKEN_PIPE) || errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED) {
		if n > 0 {
			return n, nil
		}
		return 0, io.EOF
	}
	return n, err
}

func (p *overlappedPipeIO) Write(buf []byte) (int, error) {
	if err := p.ctx.Err(); err != nil {
		return 0, err
	}
	if err := windows.ResetEvent(p.ioEvent); err != nil {
		return 0, err
	}
	var numBytes uint32
	ov := windows.Overlapped{HEvent: p.ioEvent}
	err := windows.WriteFile(p.h, buf, &numBytes, &ov)
	return p.waitAndComplete(&ov, err)
}

func pipeRPC(ctx context.Context, pipeName string, req hostRequest, waitForStartup bool) (hostResponse, error) {
	req.Protocol = hostProtocolVersion
	h, err := dialPipe(ctx, pipeName, waitForStartup)
	if err != nil {
		return hostResponse{}, err
	}
	defer windows.CloseHandle(h)

	rw, cleanup, err := newOverlappedPipeIO(ctx, h)
	if err != nil {
		return hostResponse{}, err
	}
	defer cleanup()

	if err := writeHostFrame(rw, req, maxHostRequestBytes); err != nil {
		return hostResponse{}, err
	}
	var resp hostResponse
	if err := readHostFrame(rw, &resp, maxHostResponseBytes); err != nil {
		return hostResponse{}, err
	}
	return resp, nil
}

func filetimeInt64(ft windows.Filetime) int64 {
	return (int64(ft.HighDateTime) << 32) | int64(ft.LowDateTime)
}

func queryProcessMeta(pid uint32) (creationTime int64, imagePath string, err error) {
	if pid == 0 {
		return 0, "", errors.New("进程标识无效")
	}
	proc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 0, "", err
	}
	defer windows.CloseHandle(proc)
	var ct, et, kt, ut windows.Filetime
	if err := windows.GetProcessTimes(proc, &ct, &et, &kt, &ut); err != nil {
		return 0, "", err
	}
	buf := make([]uint16, 32768)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(proc, 0, &buf[0], &size); err != nil {
		return 0, "", err
	}
	return filetimeInt64(ct), windows.UTF16ToString(buf[:size]), nil
}

func openVerifiedTermHostProcess(pid uint32, expectedCreationTime int64, access uint32) (windows.Handle, error) {
	if pid == 0 {
		return windows.InvalidHandle, errors.New("进程标识无效")
	}
	proc, err := windows.OpenProcess(access|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return windows.InvalidHandle, err
	}
	if expectedCreationTime != 0 {
		var ct, et, kt, ut windows.Filetime
		if err := windows.GetProcessTimes(proc, &ct, &et, &kt, &ut); err != nil || filetimeInt64(ct) != expectedCreationTime {
			_ = windows.CloseHandle(proc)
			return windows.InvalidHandle, errors.New("进程实例已变更")
		}
	}
	buf := make([]uint16, 32768)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(proc, 0, &buf[0], &size); err != nil {
		_ = windows.CloseHandle(proc)
		return windows.InvalidHandle, err
	}
	if !strings.EqualFold(filepath.Base(windows.UTF16ToString(buf[:size])), termHostBinaryName) {
		_ = windows.CloseHandle(proc)
		return windows.InvalidHandle, errors.New("目标进程不是终端宿主")
	}
	return proc, nil
}

func waitTermHostExit(pid uint32, expectedCreationTime int64, timeout time.Duration) {
	proc, err := openVerifiedTermHostProcess(pid, expectedCreationTime, windows.SYNCHRONIZE)
	if err != nil {
		return
	}
	defer windows.CloseHandle(proc)
	ms := uint32(timeout / time.Millisecond)
	if ms == 0 {
		ms = 1
	}
	_, _ = windows.WaitForSingleObject(proc, ms)
}

func terminateTermHostPID(pid uint32, expectedCreationTime int64) error {
	proc, err := openVerifiedTermHostProcess(pid, expectedCreationTime, windows.PROCESS_TERMINATE|windows.SYNCHRONIZE)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(proc)
	if err := windows.TerminateProcess(proc, 1); err != nil {
		return err
	}
	_, _ = windows.WaitForSingleObject(proc, 2000)
	return nil
}
