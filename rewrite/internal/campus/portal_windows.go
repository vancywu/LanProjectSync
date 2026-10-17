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

func windowCall(name string, args ...uintptr) uintptr {
	r, _, _ := user32.NewProc(name).Call(args...)
	return r
}

// Portal pages live in a separate WebView process with no Wails/App bindings.
// Its message channel accepts status strings only, never native commands.
func portal(ctx context.Context, data string, p stored, manual bool) error {
	return portalWithProbe(ctx, data, p, manual, online, matchingSSID)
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
func portalWithProbe(ctx context.Context, data string, p stored, manual bool, probe func(context.Context) bool, networkMatches func(string) bool) error {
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
		switch message {
		case "manual-required":
			stopFilling = true
			show("请在认证页填写验证码或补充信息")
		case "authentication-rejected":
			stopFilling = true
			show("认证未通过，请检查账号密码和网页提示")
		case "invalid-selector":
			stopFilling = true
			show("高级选择器无效，请修改配置")
		case "filled":
			stopFilling = true
			show("请在认证页完成登录")
		}
	}
	browser.Navigate(p.URL)
	browser.Resize()
	stop := make(chan struct{})
	defer close(stop)
	// Network and SSID checks remain off the UI thread. Credentials are injected
	// only after BOTH the current SSID and top-level page origin have been checked.
	go func() {
		ticker := time.NewTicker(1500 * time.Millisecond)
		defer ticker.Stop()
		attempts := 0
		for {
			select {
			case <-stop:
				return
			case <-ctx.Done():
				post(func() {
					terminalErr = errors.New("网络认证超时，请重试")
					windowCall("PostMessageW", hwnd, 0x10, 0, 0)
				})
				return
			case <-ticker.C:
				if revisionError == nil {
					raw, e := os.ReadFile(configPath)
					if e != nil || !bytes.Equal(raw, revision) {
						post(func() {
							terminalErr = errors.New("配置已变化，已停止本次认证")
							windowCall("PostMessageW", hwnd, 0x10, 0, 0)
						})
						return
					}
				}
				if probe(ctx) {
					post(finish)
					return
				}
				if !networkMatches(p.SSID) {
					post(func() {
						terminalErr = errors.New("校园 Wi-Fi 已断开，已停止自动填写")
						windowCall("PostMessageW", hwnd, 0x10, 0, 0)
					})
					return
				}
				attempts++
				attempt := attempts
				post(func() {
					if source == nil {
						return
					}
					url, _ := source.GetSource()
					if Origin(url) != origin {
						return
					}
					if p.Username == "" || p.Password == "" {
						show("请在认证页登录，或在网络设置中保存账号密码")
						return
					}
					js := `(()=>{if(window!==window.top||location.origin!==` + string(encodedOrigin) + `)return;let result=` + script(p, stopFilling) + `;if(typeof result==='string')window.chrome.webview.postMessage(result)})()`
					browser.Eval(js)
					if attempt == 12 {
						stopFilling = true
						show("自动认证尚未完成，请查看网页提示")
					}
				})
			}
		}
	}()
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
