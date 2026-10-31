//go:build windows

package app

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"golang.org/x/sys/windows"
)

const maxRemoteDesktopFrame = 512 << 20

type subnetDeskDLL struct {
	dll       *syscall.LazyDLL
	callProc  *syscall.LazyProc
	copyFrame *syscall.LazyProc
	frameSize *syscall.LazyProc
	stringLen *syscall.LazyProc
	free      *syscall.LazyProc
}

type nativeRemoteSession struct {
	id       string
	endpoint string
	cancel   chan struct{}
	closed   bool
}

type windowsRemoteDesktop struct {
	mu              sync.Mutex
	dataDir         string
	core            *subnetDeskDLL
	initErr         error
	initDone        bool
	closed          bool
	sessions        map[string]*nativeRemoteSession
	listener        net.Listener
	http            *http.Server
	token           string
	emit            func(map[string]any)
	approvalStop    chan struct{}
	approvalStarted bool
}

func newRemoteDesktopRuntime(dataDir string, emit func(map[string]any)) remoteDesktopRuntime {
	return &windowsRemoteDesktop{dataDir: dataDir, sessions: make(map[string]*nativeRemoteSession), emit: emit, approvalStop: make(chan struct{})}
}

func (r *windowsRemoteDesktop) loadCoreLocked() error {
	if r.initDone {
		return r.initErr
	}
	r.initDone = true
	if runtime.GOOS != "windows" {
		r.initErr = errors.New("SubnetDesk 原生桌面引擎仅支持 Windows")
		return r.initErr
	}
	exe, err := os.Executable()
	if err != nil {
		r.initErr = err
		return err
	}
	enginePath := filepath.Join(filepath.Dir(exe), "engine", "librustdesk.dll")
	info, err := os.Lstat(enginePath)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		r.initErr = fmt.Errorf("缺少原生远程桌面引擎：%s", enginePath)
		return r.initErr
	}
	dll := syscall.NewLazyDLL(enginePath)
	if err := dll.Load(); err != nil {
		r.initErr = fmt.Errorf("加载原生远程桌面引擎失败：%w", err)
		return r.initErr
	}
	r.core = &subnetDeskDLL{
		dll:       dll,
		callProc:  dll.NewProc("gs_call_json"),
		copyFrame: dll.NewProc("gs_copy_frame"),
		frameSize: dll.NewProc("gs_frame_size"),
		stringLen: dll.NewProc("gs_string_len"),
		free:      dll.NewProc("gs_free_string"),
	}
	for name, proc := range map[string]*syscall.LazyProc{
		"gs_call_json":   r.core.callProc,
		"gs_copy_frame":  r.core.copyFrame,
		"gs_frame_size":  r.core.frameSize,
		"gs_string_len":  r.core.stringLen,
		"gs_free_string": r.core.free,
	} {
		if err := proc.Find(); err != nil {
			r.initErr = fmt.Errorf("原生引擎缺少入口 %s：%w", name, err)
			return r.initErr
		}
	}
	if err := r.core.callJSON(map[string]any{"action": "init", "data_dir": r.dataDir}, nil); err != nil {
		r.initErr = err
		return err
	}
	if !r.approvalStarted {
		r.approvalStarted = true
		go r.pollAuthorizationRequests(r.approvalStop)
	}
	return nil
}

func readRustString(pointer, length uintptr) (string, error) {
	if pointer == 0 || length == 0 || length > 8<<20 {
		return "", nil
	}
	data := make([]byte, int(length))
	var read uintptr
	if err := windows.ReadProcessMemory(windows.CurrentProcess(), pointer, &data[0], length, &read); err != nil {
		return "", fmt.Errorf("读取原生桌面引擎结果失败：%w", err)
	}
	if read != length {
		return "", fmt.Errorf("读取原生桌面引擎结果不完整：%d/%d 字节", read, length)
	}
	return string(data), nil
}

func (c *subnetDeskDLL) callJSON(request any, output any) error {
	payload, err := json.Marshal(request)
	if err != nil {
		return err
	}
	buffer := append(payload, 0)
	value, _, _ := c.callProc.Call(uintptr(unsafe.Pointer(&buffer[0])))
	runtime.KeepAlive(buffer)
	if value == 0 {
		return errors.New("原生引擎没有返回结果")
	}
	length, _, _ := c.stringLen.Call(value)
	result, readErr := readRustString(value, length)
	_, _, _ = c.free.Call(value)
	if readErr != nil {
		return readErr
	}
	if result == "" {
		return nil
	}
	var envelope struct {
		Error string `json:"error"`
	}
	if json.Unmarshal([]byte(result), &envelope) == nil && envelope.Error != "" {
		return errors.New(envelope.Error)
	}
	if output == nil {
		return nil
	}
	if err := json.Unmarshal([]byte(result), output); err != nil {
		return fmt.Errorf("解析原生引擎结果失败：%w", err)
	}
	return nil
}

func (r *windowsRemoteDesktop) ensureCore() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return errors.New("远程桌面引擎已关闭")
	}
	return r.loadCoreLocked()
}

func (r *windowsRemoteDesktop) call(request any, output any) error {
	if err := r.ensureCore(); err != nil {
		return err
	}
	r.mu.Lock()
	core := r.core
	r.mu.Unlock()
	return core.callJSON(request, output)
}

func (r *windowsRemoteDesktop) Status() (RemoteDesktopState, error) {
	state := RemoteDesktopState{Supported: true}
	if err := r.ensureCore(); err != nil {
		state.Error = err.Error()
		return state, err
	}
	state.Initialized = true
	var host RemoteDesktopHost
	if err := r.call(map[string]any{"action": "host_status"}, &host); err != nil {
		state.Error = err.Error()
		return state, err
	}
	state.Host = host
	state.Version = "SubnetDesk LAN core"
	return state, nil
}

func (r *windowsRemoteDesktop) SetHostEnabled(enabled bool) error {
	return r.call(map[string]any{"action": "set_host_enabled", "enabled": enabled}, nil)
}

func (r *windowsRemoteDesktop) DecideAuthorization(requestID string, approved bool) error {
	return r.call(map[string]any{"action": "decide_approval", "approval_id": requestID, "approved": approved}, nil)
}

func (r *windowsRemoteDesktop) startStreamServerLocked() error {
	if r.listener != nil {
		return nil
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		_ = listener.Close()
		return err
	}
	r.token = hex.EncodeToString(key[:])
	r.listener = listener
	mux := http.NewServeMux()
	mux.HandleFunc("/stream", r.serveFrames)
	r.http = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = r.http.Serve(listener) }()
	return nil
}

func (r *windowsRemoteDesktop) ConnectApproved(endpoint, requestID string) (RemoteDesktopSession, error) {
	if strings.TrimSpace(endpoint) == "" || len(endpoint) > 512 {
		return RemoteDesktopSession{}, errors.New("设备地址无效")
	}
	if _, err := uuid.Parse(requestID); err != nil {
		return RemoteDesktopSession{}, errors.New("授权请求标识无效")
	}
	if _, _, err := net.SplitHostPort(endpoint); err != nil {
		return RemoteDesktopSession{}, fmt.Errorf("设备地址应包含端口：%w", err)
	}
	if err := r.ensureCore(); err != nil {
		return RemoteDesktopSession{}, err
	}
	id := uuid.NewString()
	if err := r.call(map[string]any{
		"action": "connect", "session_id": id, "endpoint": endpoint,
		"username": "__generalstore_approval__", "password": requestID,
	}, nil); err != nil {
		return RemoteDesktopSession{}, err
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		_ = r.core.callJSON(map[string]any{"action": "close", "session_id": id}, nil)
		return RemoteDesktopSession{}, errors.New("远程桌面引擎已关闭")
	}
	if err := r.startStreamServerLocked(); err != nil {
		r.mu.Unlock()
		_ = r.core.callJSON(map[string]any{"action": "close", "session_id": id}, nil)
		return RemoteDesktopSession{}, err
	}
	session := &nativeRemoteSession{id: id, endpoint: endpoint, cancel: make(chan struct{})}
	r.sessions[id] = session
	port := r.listener.Addr().(*net.TCPAddr).Port
	url := fmt.Sprintf("ws://127.0.0.1:%d/stream?session=%s&token=%s", port, id, r.token)
	r.mu.Unlock()
	go r.pollSessionEvents(session)
	return RemoteDesktopSession{ID: id, Endpoint: endpoint, StreamURL: url, Token: r.token}, nil
}

func (r *windowsRemoteDesktop) pollAuthorizationRequests(stop <-chan struct{}) {
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
		var request *RemoteDesktopAuthorizationRequest
		if err := r.call(map[string]any{"action": "next_approval"}, &request); err != nil || request == nil || request.ID == "" {
			continue
		}
		if r.emit != nil {
			r.emit(map[string]any{
				"type":            "authorization_request",
				"request_id":      request.ID,
				"peer_id":         request.PeerID,
				"peer_name":       request.PeerName,
				"address":         request.Address,
				"expires_in_secs": request.ExpiresInSec,
			})
		}
	}
}

func (r *windowsRemoteDesktop) pollSessionEvents(session *nativeRemoteSession) {
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-session.cancel:
			return
		case <-ticker.C:
		}
		var event map[string]any
		if err := r.call(map[string]any{"action": "event", "session_id": session.id}, &event); err != nil {
			continue
		}
		if event == nil {
			continue
		}
		if event["type"] == "frame" || event["type"] == "texture" {
			continue
		}
		data, _ := event["data"].(string)
		var inner map[string]any
		if data != "" {
			_ = json.Unmarshal([]byte(data), &inner)
		}
		if inner == nil {
			inner = event
		}
		inner["session_id"] = session.id
		if name, _ := inner["name"].(string); name == "connection_ready" {
			inner["connected"] = true
		}
		if r.emit != nil {
			r.emit(inner)
		}
	}
}

func (r *windowsRemoteDesktop) CloseSession(sessionID string) error {
	r.mu.Lock()
	session := r.sessions[sessionID]
	if session != nil {
		delete(r.sessions, sessionID)
		if !session.closed {
			close(session.cancel)
			session.closed = true
		}
	}
	r.mu.Unlock()
	if session == nil {
		return nil
	}
	return r.call(map[string]any{"action": "close", "session_id": sessionID}, nil)
}

func (r *windowsRemoteDesktop) SendMouse(sessionID string, event map[string]string) error {
	encoded, err := json.Marshal(event)
	if err != nil {
		return err
	}
	return r.call(map[string]any{"action": "mouse", "session_id": sessionID, "mouse": string(encoded)}, nil)
}

func (r *windowsRemoteDesktop) SendKey(sessionID, key string, down, press, alt, ctrl, shift, command bool) error {
	return r.call(map[string]any{
		"action": "key", "session_id": sessionID, "name": key, "down": down, "press": press,
		"alt": alt, "ctrl": ctrl, "shift": shift, "command": command,
	}, nil)
}

func (r *windowsRemoteDesktop) SendText(sessionID, value string) error {
	return r.call(map[string]any{"action": "text", "session_id": sessionID, "name": value}, nil)
}

func (r *windowsRemoteDesktop) SetFocus(sessionID string, focused bool) error {
	return r.call(map[string]any{"action": "enter", "session_id": sessionID, "enabled": focused}, nil)
}

func (r *windowsRemoteDesktop) ActiveSessions() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.sessions)
}

func (r *windowsRemoteDesktop) Close() {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.closed = true
	close(r.approvalStop)
	sessions := make([]string, 0, len(r.sessions))
	for id, session := range r.sessions {
		sessions = append(sessions, id)
		if !session.closed {
			close(session.cancel)
			session.closed = true
		}
	}
	server, listener := r.http, r.listener
	core := r.core
	r.mu.Unlock()
	for _, id := range sessions {
		if core != nil {
			_ = core.callJSON(map[string]any{"action": "close", "session_id": id}, nil)
		}
	}
	if server != nil {
		_ = server.Close()
	} else if listener != nil {
		_ = listener.Close()
	}
}

func (r *windowsRemoteDesktop) serveFrames(w http.ResponseWriter, request *http.Request) {
	remoteHost, _, err := net.SplitHostPort(request.RemoteAddr)
	if err != nil || !net.ParseIP(remoteHost).IsLoopback() {
		http.Error(w, "local browser connection required", http.StatusForbidden)
		return
	}
	provided := request.URL.Query().Get("token")
	r.mu.Lock()
	expected := r.token
	session := r.sessions[request.URL.Query().Get("session")]
	core := r.core
	r.mu.Unlock()
	if session == nil || len(provided) != len(expected) || subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) != 1 {
		http.Error(w, "invalid stream token", http.StatusForbidden)
		return
	}
	upgrader := websocket.Upgrader{ReadBufferSize: 1024, WriteBufferSize: 64 * 1024, CheckOrigin: func(*http.Request) bool { return true }}
	conn, err := upgrader.Upgrade(w, request, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	readClosed := make(chan struct{})
	go func() {
		defer close(readClosed)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()
	ticker := time.NewTicker(33 * time.Millisecond)
	defer ticker.Stop()
	var buffer []byte
	var payload []byte
	for {
		select {
		case <-readClosed:
			return
		case <-session.cancel:
			return
		case <-ticker.C:
		}
		id := append([]byte(session.id), 0)
		frameSize, _, _ := core.frameSize.Call(uintptr(unsafe.Pointer(&id[0])), 0)
		runtime.KeepAlive(id)
		if frameSize == 0 || frameSize > maxRemoteDesktopFrame {
			continue
		}
		size := int(frameSize)
		if size != len(buffer) {
			buffer = make([]byte, size)
			payload = make([]byte, 16+size)
		}
		var width, height, stride uintptr
		copied, _, _ := core.copyFrame.Call(
			uintptr(unsafe.Pointer(&id[0])), 0,
			uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)),
			uintptr(unsafe.Pointer(&width)), uintptr(unsafe.Pointer(&height)), uintptr(unsafe.Pointer(&stride)),
		)
		runtime.KeepAlive(id)
		runtime.KeepAlive(buffer)
		length := int64(int32(copied))
		if length <= 0 || length > int64(len(buffer)) || width == 0 || height == 0 || stride == 0 {
			continue
		}
		binary.BigEndian.PutUint32(payload[0:4], uint32(width))
		binary.BigEndian.PutUint32(payload[4:8], uint32(height))
		binary.BigEndian.PutUint32(payload[8:12], uint32(stride))
		binary.BigEndian.PutUint32(payload[12:16], uint32(length))
		copy(payload[16:16+int(length)], buffer[:length])
		_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
		if err := conn.WriteMessage(websocket.BinaryMessage, payload[:16+int(length)]); err != nil {
			return
		}
	}
}

var _ remoteDesktopRuntime = (*windowsRemoteDesktop)(nil)
