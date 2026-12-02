//go:build darwin

package terminal

/*
#include <libproc.h>
#include <sys/proc_info.h>
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const darwinTermHostBinaryName = "GeneralStore-TermHost"

func queryProcessMeta(pid uint32) (creationTime int64, imagePath string, err error) {
	if pid == 0 {
		return 0, "", errors.New("进程标识无效")
	}
	var bsd C.struct_proc_bsdinfo
	rc := C.proc_pidinfo(
		C.int(pid),
		C.PROC_PIDTBSDINFO,
		0,
		unsafe.Pointer(&bsd),
		C.int(C.sizeof_struct_proc_bsdinfo),
	)
	if rc <= 0 {
		return 0, "", errors.New("无法读取进程启动信息")
	}
	pathBuf := make([]byte, C.PROC_PIDPATHINFO_MAXSIZE)
	n := C.proc_pidpath(C.int(pid), unsafe.Pointer(&pathBuf[0]), C.uint32_t(len(pathBuf)))
	if n <= 0 {
		return 0, "", errors.New("无法读取进程可执行路径")
	}
	creationTime = int64(bsd.pbi_start_tvsec)*1_000_000 + int64(bsd.pbi_start_tvusec)
	return creationTime, string(pathBuf[:n]), nil
}

func verifyTermHostProcess(pid uint32, expectedCreationTime int64) error {
	if pid == 0 {
		return errors.New("进程标识无效")
	}
	procTime, imagePath, err := queryProcessMeta(pid)
	if err != nil {
		return err
	}
	if expectedCreationTime != 0 && procTime != expectedCreationTime {
		return errors.New("进程实例已变更")
	}
	if filepath.Base(imagePath) != darwinTermHostBinaryName {
		return errors.New("目标进程不是终端宿主")
	}
	return nil
}

func waitTermHostExit(pid uint32, expectedCreationTime int64, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for {
		if err := verifyTermHostProcess(pid, expectedCreationTime); err != nil {
			return
		}
		if time.Now().After(deadline) {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func terminateTermHostPID(pid uint32, expectedCreationTime int64) error {
	if err := verifyTermHostProcess(pid, expectedCreationTime); err != nil {
		return err
	}
	if err := syscall.Kill(int(pid), syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	waitTermHostExit(pid, expectedCreationTime, time.Second)
	if verifyTermHostProcess(pid, expectedCreationTime) == nil {
		if err := syscall.Kill(int(pid), syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			return err
		}
		waitTermHostExit(pid, expectedCreationTime, time.Second)
	}
	return nil
}

func termHostSocketDirs() []string {
	sub := fmt.Sprintf("gs-th-%d", os.Getuid())
	dirs := []string{}
	if tmp := strings.TrimSpace(os.TempDir()); tmp != "" {
		dirs = append(dirs, filepath.Join(tmp, sub))
	}
	dirs = append(dirs, filepath.Join("/tmp", sub))
	return dirs
}

func termHostSocketPath(sessionID string) (string, error) {
	cleanID := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return -1
	}, sessionID)
	if cleanID == "" {
		return "", errors.New("终端会话标识无效")
	}
	shortID := cleanID
	if len(shortID) > 24 {
		shortID = shortID[:24]
	}
	for _, dir := range termHostSocketDirs() {
		candidate := filepath.Join(dir, shortID+".sock")
		// Darwin sun_path limit is 104 bytes including NUL terminator.
		if len(candidate) >= 100 {
			continue
		}
		if err := os.MkdirAll(dir, 0700); err != nil {
			continue
		}
		_ = os.Chmod(dir, 0700)
		return candidate, nil
	}
	return "", errors.New("无法创建终端宿主通信目录")
}

func resolveLexicalClean(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	parent := filepath.Dir(abs)
	if resolved, err := filepath.EvalSymlinks(parent); err == nil {
		return filepath.Clean(filepath.Join(resolved, filepath.Base(abs)))
	}
	return filepath.Clean(abs)
}

func validDarwinSocketPath(sockPath string) bool {
	if sockPath == "" || len(sockPath) >= 104 || !strings.HasSuffix(sockPath, ".sock") {
		return false
	}
	cleanSock := resolveLexicalClean(sockPath)
	sockDir := filepath.Dir(cleanSock)
	base := filepath.Base(cleanSock)
	if base == ".sock" || strings.ContainsAny(base, `/\`) {
		return false
	}
	for _, dir := range termHostSocketDirs() {
		if sockDir == resolveLexicalClean(dir) {
			return true
		}
	}
	return false
}

func dialUnixSocket(ctx context.Context, sockPath string, waitForStartup bool) (net.Conn, error) {
	dialer := net.Dialer{}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		conn, err := dialer.DialContext(ctx, "unix", sockPath)
		if err == nil {
			return conn, nil
		}
		if waitForStartup && (errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED)) {
			timer := time.NewTimer(20 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
			}
			continue
		}
		return nil, err
	}
}

func pipeRPC(ctx context.Context, sockPath string, req hostRequest, waitForStartup bool) (hostResponse, error) {
	req.Protocol = hostProtocolVersion
	conn, err := dialUnixSocket(ctx, sockPath, waitForStartup)
	if err != nil {
		return hostResponse{}, err
	}
	stopClose := context.AfterFunc(ctx, func() {
		_ = conn.Close()
	})
	defer func() {
		stopClose()
		_ = conn.Close()
	}()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	if err := writeHostFrame(conn, req, maxHostRequestBytes); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return hostResponse{}, ctxErr
		}
		return hostResponse{}, err
	}
	var resp hostResponse
	if err := readHostFrame(conn, &resp, maxHostResponseBytes); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return hostResponse{}, ctxErr
		}
		return hostResponse{}, err
	}
	return resp, nil
}
