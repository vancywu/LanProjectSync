//go:build windows

package campus

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/wailsapp/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
)

var user32 = windows.NewLazySystemDLL("user32.dll")

type windowClass struct {
	Size, Style                        uint32
	Proc                               uintptr
	ClassExtra, WindowExtra            int32
	Instance, Icon, Cursor, Background uintptr
	Menu, Name                         *uint16
	SmallIcon                          uintptr
}
type windowMessage struct {
	Window  uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	X, Y    int32
	Private uint32
}

// portalStatus maps a status string from the injected page script to a message
// for the manual window. Unknown statuses are ignored: the loop keeps probing
// and the page stays interactive.
func portalStatus(message string) (string, bool) {
	switch {
	case strings.HasPrefix(message, "authentication-rejected"):
		return "认证未通过，请检查账号密码和网页提示", true
	case message == "submission-unconfirmed":
		return "提交结果未确认，请在认证页确认是否已登录", true
	case message == "missing-service":
		return "认证页找不到配置的服务，请检查网络设置", true
	case message == "manual-required":
		return "请在认证页填写验证码或补充信息", true
	case message == "invalid-selector":
		return "高级选择器无效，请修改配置", true
	case message == "filled":
		return "请在认证页完成登录", true
	}
	return "", false
}

func windowCall(name string, args ...uintptr) uintptr {
	r, _, _ := user32.NewProc(name).Call(args...)
	return r
}

// Portal pages live in a separate WebView process with no Wails/App bindings.
// Its message channel accepts status strings only, never native commands.
func portal(ctx context.Context, data string, p stored, manual bool, probe func(context.Context) bool) error {
	return portalWithProbe(ctx, data, p, manual, probe, networkAvailable)
}
func initializeSTA() error {
	err := ole.CoInitializeEx(0, ole.COINIT_APARTMENTTHREADED)
	if err == nil {
		return nil
	}
	var comErr *ole.OleError
	if errors.As(err, &comErr) {
		// S_FALSE is successful re-initialization, not a failure. The WebView2
		// dependency already initializes STA on the EXE's main OS thread.
		// Both S_OK and S_FALSE require a matching CoUninitialize.
		if comErr.Code() == 1 {
			return nil
		}
		return fmt.Errorf("无法初始化认证浏览器（0x%08X）", comErr.Code())
	}
	return fmt.Errorf("无法初始化认证浏览器：%w", err)
}
func portalWithProbe(ctx context.Context, data string, p stored, manual bool, probe func(context.Context) bool, networkMatches func(stored) bool) error {
	configPath := filepath.Join(data, "network-auth.dat")
	revision, revisionError := os.ReadFile(configPath)
	if e := initializeSTA(); e != nil {
		return e
	}
	defer ole.CoUninitialize()
	browser := edge.NewChromium()
	browser.SetErrorCallback(func(error) { writeResult(data, "error", "认证浏览器启动失败，请检查 WebView2 Runtime") })
	cache, e := os.MkdirTemp("", "LanProjectSync-Portal-*")
	if e != nil {
		return e
	}
	browser.DataPath = cache
	defer func() { _ = os.RemoveAll(cache) }()
	browser.AdditionalBrowserArgs = []string{"--no-proxy-server", "--disable-features=msEdgeSidebarV2"}
	browser.SetGlobalPermission(edge.CoreWebView2PermissionStateDeny)
	var hwnd uintptr
	work := make(chan func(), 16)
	var mu sync.Mutex
	closed := false
	post := func(f func()) {
		mu.Lock()
		defer mu.Unlock()
		if closed {
			return
		}
		select {
		case work <- f:
			windowCall("PostMessageW", hwnd, 0x8001, 0, 0)
		default:
		}
	}
	var terminalErr error
	finished := false
	show := func(message string) {
		writeResult(data, "manual", message)
		windowCall("ShowWindow", hwnd, 5)
		windowCall("SetForegroundWindow", hwnd)
	}
	finish := func() {
		if finished {
			return
		}
		finished = true
		writeResult(data, "online", "网络认证成功")
		windowCall("PostMessageW", hwnd, 0x10, 0, 0)
	}
	title, _ := windows.UTF16PtrFromString("邻同步 · 网络")
	className, _ := windows.UTF16PtrFromString("LanProjectSyncCampusPortal")
	proc := windows.NewCallback(func(h uintptr, msg uint32, w, l uintptr) uintptr {
		switch msg {
		case 5:
			if browser.GetController() != nil {
				browser.Resize()
			}
			return 0
		case 0x8001:
			select {
			case f := <-work:
				f()
			default:
			}
			return 0
		case 0x10:
			browser.ShuttingDown()
			windowCall("DestroyWindow", h)
			return 0
		case 2:
			windowCall("PostQuitMessage", 0)
			return 0
		}
		return windowCall("DefWindowProcW", h, uintptr(msg), w, l)
	})
	wc := windowClass{Proc: proc, Name: className}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if windowCall("RegisterClassExW", uintptr(unsafe.Pointer(&wc))) == 0 {
		return errors.New("无法创建认证窗口")
	}
	defer windowCall("UnregisterClassW", uintptr(unsafe.Pointer(className)), 0)
	hwnd = windowCall("CreateWindowExW", 0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(title)), 0x00cf0000, 100, 80, 1000, 750, 0, 0, 0, 0)
	if hwnd == 0 {
		return errors.New("无法创建认证窗口")
	}
	if manual {
		windowCall("ShowWindow", hwnd, 5)
	}
	if !browser.Embed(hwnd) {
		return errors.New("无法启动 WebView2 认证浏览器")
	}
	if settings, err := browser.GetSettings(); err == nil {
		_ = settings.PutAreHostObjectsAllowed(false)
		_ = settings.PutAreDevToolsEnabled(false)
		_ = settings.PutIsStatusBarEnabled(false)
	}
	defer func() {
		controller := browser.GetController()
		if controller != nil {
			vtable := *(*unsafe.Pointer)(unsafe.Pointer(controller))
			methods := unsafe.Slice((*uintptr)(vtable), 26)
			syscall.SyscallN(methods[24], uintptr(unsafe.Pointer(controller)))
			controller.Release()
		}
	}()
	_ = browser.PutIsGeneralAutofillEnabled(false)
	_ = browser.PutIsPasswordAutosaveEnabled(false)
	browser.Init(bootstrap(p.Profile))
	browser.Init("window.open=()=>null")
	origin := Origin(p.URL)
	encodedOrigin, _ := json.Marshal(origin)
	var source *edge.ICoreWebView2
	stopFilling := false
	browser.NavigationCompletedCallback = func(sender *edge.ICoreWebView2, _ *edge.ICoreWebView2NavigationCompletedEventArgs) {
		source = sender
		url, _ := sender.GetSource()
		if Origin(url) != origin {
			show("认证地址已变化，请核实后更新设置")
		}
	}
	browser.MessageCallback = func(message string, sender *edge.ICoreWebView2, args *edge.ICoreWebView2WebMessageReceivedEventArgs) {
		url, _ := args.GetSource()
		if Origin(url) != origin || len(message) > 100 {
			return
		}
		if text, ok := portalStatus(message); ok {
			stopFilling = true
			show(text)
		}
	}
	browser.Navigate(p.URL)
	browser.Resize()
	stop := make(chan struct{})
	defer close(stop)
	// Network and SSID checks remain off the UI thread. Credentials are injected
	// only after BOTH the current SSID and top-level page origin have been checked.
	halt := func(err error) {
		post(func() {
			terminalErr = err
			windowCall("PostMessageW", hwnd, 0x10, 0, 0)
		})
	}

	loop := &portalLoop{ctx: ctx, stop: stop, post: post, halt: halt, finish: finish, show: show, probe: probe, networkMatches: networkMatches, p: p, origin: origin, encodedOrigin: encodedOrigin, source: func() *edge.ICoreWebView2 { return source }, browser: browser, stopFilling: &stopFilling, revision: revision, revisionError: revisionError, configPath: configPath}
	go loop.run()
	var msg windowMessage
	for {
		r := windowCall("GetMessageW", uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if r == 0 || int32(r) == -1 {
			break
		}
		windowCall("TranslateMessage", uintptr(unsafe.Pointer(&msg)))
		windowCall("DispatchMessageW", uintptr(unsafe.Pointer(&msg)))
	}
	mu.Lock()
	closed = true
	mu.Unlock()
	if terminalErr != nil {
		return terminalErr
	}
	if !finished {
		writeResult(data, "idle", "认证窗口已关闭")
	}
	return nil
}

// portalLoop 把认证窗口的后台探测循环从窗口过程里拆出来。它只通过构造时
// 注入的闭包访问窗口句柄与浏览器实例，状态仍由 portalWithProbe 持有。
type portalLoop struct {
	ctx            context.Context
	stop           <-chan struct{}
	post           func(func())
	halt           func(error)
	finish         func()
	show           func(string)
	probe          func(context.Context) bool
	networkMatches func(stored) bool
	p              stored
	origin         string
	encodedOrigin  []byte
	source         func() *edge.ICoreWebView2
	browser        *edge.Chromium
	stopFilling    *bool
	revision       []byte
	revisionError  error
	configPath     string
}

func (l *portalLoop) run() {
	ticker := time.NewTicker(1500 * time.Millisecond)
	defer ticker.Stop()
	attempts := 0
	for {
		select {
		case <-l.stop:
			return
		case <-l.ctx.Done():
			l.halt(errors.New("网络认证超时，请重试"))
			return
		case <-ticker.C:
			if l.revisionError == nil {
				raw, e := os.ReadFile(l.configPath)
				if e != nil || !bytes.Equal(raw, l.revision) {
					l.halt(errors.New("配置已变化，已停止本次认证"))
					return
				}
			}
			if l.probe(l.ctx) {
				l.post(l.finish)
				return
			}
			if !l.networkMatches(l.p) {
				message := "校园 Wi-Fi 已断开，已停止自动填写"
				if l.p.wired() {
					message = "网线已断开，已停止自动填写"
				}
				l.halt(errors.New(message))
				return
			}
			attempts++
			attempt := attempts
			l.post(func() {
				if l.source() == nil {
					return
				}
				url, _ := l.source().GetSource()
				if Origin(url) != l.origin {
					return
				}
				if l.p.Username == "" || l.p.Password == "" {
					l.show("请在认证页登录，或在网络设置中保存账号密码")
					return
				}
				js := `(()=>{if(window!==window.top||location.origin!==` + string(l.encodedOrigin) + `)return;let result=` + script(l.p, *l.stopFilling) + `;if(typeof result==='string')window.chrome.webview.postMessage(result)})()`
				l.browser.Eval(js)
				if attempt == 12 {
					*l.stopFilling = true
					l.show("自动认证尚未完成，请查看网页提示")
				}
			})
		}
	}
}
