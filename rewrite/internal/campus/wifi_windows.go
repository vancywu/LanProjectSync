//go:build windows

package campus

// Native WLAN layouts and connection policy adapted from CampusConnect's
// Windows/source/WifiService.cs (MIT, see upstream/LICENSE).
import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var wlan = windows.NewLazySystemDLL("wlanapi.dll")

type wifiInterface struct {
	ID          windows.GUID
	Description [256]uint16
	State       uint32
}
type ssid struct {
	Length uint32
	Bytes  [32]byte
}

func (s ssid) text() string {
	if s.Length > 32 {
		return ""
	}
	return string(s.Bytes[:s.Length])
}

type association struct {
	SSID                       ssid
	Bss                        uint32
	Bssid                      [6]byte
	Phy, Index, Signal, Rx, Tx uint32
}
type wifiConnection struct {
	State, Mode                  uint32
	Profile                      [256]uint16
	Association                  association
	Security, OneX, Auth, Cipher uint32
}
type availableNetwork struct {
	Profile                                               [256]uint16
	SSID                                                  ssid
	Bss, Count, Connectable, Reason, PhyCount             uint32
	Phys                                                  [8]uint32
	More, Signal, Security, Auth, Cipher, Flags, Reserved uint32
}
type connectionParams struct {
	Mode        uint32
	Profile     *uint16
	SSID, Bssid uintptr
	Bss, Flags  uint32
}

func wlanCall(name string, args ...uintptr) error {
	code, _, _ := wlan.NewProc(name).Call(args...)
	if code != 0 {
		return windows.Errno(code)
	}
	return nil
}
func freeWlan(p unsafe.Pointer) { _, _, _ = wlan.NewProc("WlanFreeMemory").Call(uintptr(p)) }
func wifiInterfaces(h uintptr) ([]wifiInterface, error) {
	var p unsafe.Pointer
	if e := wlanCall("WlanEnumInterfaces", h, 0, uintptr(unsafe.Pointer(&p))); e != nil {
		return nil, e
	}
	defer freeWlan(p)
	n := *(*uint32)(p)
	if n > 1024 {
		return nil, errors.New("无线接口数据无效")
	}
	return append([]wifiInterface(nil), unsafe.Slice((*wifiInterface)(unsafe.Add(p, 8)), n)...), nil
}
func currentSSID(h uintptr, id *windows.GUID) string {
	var p unsafe.Pointer
	var size, kind uint32
	if e := wlanCall("WlanQueryInterface", h, uintptr(unsafe.Pointer(id)), 7, 0, uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&p)), uintptr(unsafe.Pointer(&kind))); e != nil {
		return ""
	}
	defer freeWlan(p)
	if uintptr(size) < unsafe.Sizeof(wifiConnection{}) {
		return ""
	}
	v := (*wifiConnection)(p)
	if v.State != 1 {
		return ""
	}
	return v.Association.SSID.text()
}
func wifiHandle() (uintptr, error) {
	var h uintptr
	var version uint32
	e := wlanCall("WlanOpenHandle", 2, 0, uintptr(unsafe.Pointer(&version)), uintptr(unsafe.Pointer(&h)))
	return h, e
}
func matchingSSID(target string) bool {
	if target == "" {
		return true
	}
	h, e := wifiHandle()
	if e != nil {
		return false
	}
	defer wlanCall("WlanCloseHandle", h, 0)
	list, e := wifiInterfaces(h)
	if e != nil {
		return false
	}
	for _, item := range list {
		if currentSSID(h, &item.ID) == target {
			return true
		}
	}
	return false
}
func waitWifiDisconnected(ctx context.Context, h uintptr, id *windows.GUID, target string) error {
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		if currentSSID(h, id) != target {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return errors.New("断开当前 Wi-Fi 超时")
		case <-ticker.C:
		}
	}
}

func ensureWiFi(ctx context.Context, target string, reconnect bool) error {
	if target == "" {
		return nil
	}
	h, e := wifiHandle()
	if e != nil {
		return errors.New("无法访问 Wi-Fi，请检查无线网卡和定位权限")
	}
	defer wlanCall("WlanCloseHandle", h, 0)
	list, e := wifiInterfaces(h)
	if e != nil {
		return errors.New("无法读取 Wi-Fi 状态")
	}
	if reconnect {
		for _, item := range list {
			if currentSSID(h, &item.ID) != target {
				continue
			}
			if e = wlanCall("WlanDisconnect", h, uintptr(unsafe.Pointer(&item.ID)), 0); e != nil {
				return errors.New("无法断开当前 Wi-Fi")
			}
			// Windows can reconnect the saved profile before the poll observes the
			// gap. The WlanConnect below is then skipped, but the portal still runs;
			// aborting here would defeat the daily re-authentication.
			_ = waitWifiDisconnected(ctx, h, &item.ID, target)
			break
		}
	} else {
		for _, item := range list {
			if currentSSID(h, &item.ID) == target {
				return nil
			}
		}
	}
	for _, item := range list {
		_ = wlanCall("WlanScan", h, uintptr(unsafe.Pointer(&item.ID)), 0, 0, 0)
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(1800 * time.Millisecond):
	}
	for _, item := range list {
		var p unsafe.Pointer
		if e = wlanCall("WlanGetAvailableNetworkList", h, uintptr(unsafe.Pointer(&item.ID)), 0, 0, uintptr(unsafe.Pointer(&p))); e != nil {
			continue
		}
		count := *(*uint32)(p)
		if count > 10000 {
			freeWlan(p)
			return errors.New("无线列表数据无效")
		}
		networks := append([]availableNetwork(nil), unsafe.Slice((*availableNetwork)(unsafe.Add(p, 8)), count)...)
		freeWlan(p)
		for _, n := range networks {
			if n.SSID.text() != target || n.Connectable == 0 {
				continue
			}
			profile := windows.UTF16ToString(n.Profile[:])
			if profile == "" {
				if n.Security != 0 {
					return errors.New("请先在 Windows 设置中连接并保存该 Wi-Fi")
				}
				profile = "LanProjectSync-" + hex.EncodeToString([]byte(target))
				var b bytes.Buffer
				_ = xml.EscapeText(&b, []byte(profile))
				body := `<?xml version="1.0"?><WLANProfile xmlns="http://www.microsoft.com/networking/WLAN/profile/v1"><name>` + b.String() + `</name><SSIDConfig><SSID><hex>` + hex.EncodeToString([]byte(target)) + `</hex></SSID></SSIDConfig><connectionType>ESS</connectionType><connectionMode>manual</connectionMode><MSM><security><authEncryption><authentication>open</authentication><encryption>none</encryption><useOneX>false</useOneX></authEncryption></security></MSM></WLANProfile>`
				x, _ := windows.UTF16PtrFromString(body)
				var reason uint32
				if e = wlanCall("WlanSetProfile", h, uintptr(unsafe.Pointer(&item.ID)), 2, uintptr(unsafe.Pointer(x)), 0, 1, 0, uintptr(unsafe.Pointer(&reason))); e != nil {
					return errors.New("无法保存校园 Wi-Fi 配置")
				}
			}
			if currentSSID(h, &item.ID) == target {
				return nil
			}
			ptr, _ := windows.UTF16PtrFromString(profile)
			params := connectionParams{Profile: ptr, Bss: 1}
			if e = wlanCall("WlanConnect", h, uintptr(unsafe.Pointer(&item.ID)), uintptr(unsafe.Pointer(&params)), 0); e != nil {
				return errors.New("连接校园 Wi-Fi 失败")
			}
			for i := 0; i < 40; i++ {
				if currentSSID(h, &item.ID) == target {
					return nil
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(500 * time.Millisecond):
				}
			}
			return errors.New("连接校园 Wi-Fi 超时")
		}
	}
	return fmt.Errorf("未找到 Wi-Fi：%s", target)
}
