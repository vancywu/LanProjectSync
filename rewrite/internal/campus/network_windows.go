//go:build windows

package campus

// Wired support follows CampusConnect's Connectivity.cs/WiredAuthentication.cs,
// but only the web-portal path is ported: the school page is opened exactly as
// on Wi-Fi. System PPPoE/802.1X and client launching are intentionally absent.
import (
	"context"
	"errors"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// IF_TYPE_* values from ipifcons.h. x/sys only exports Ethernet and Wi-Fi.
const (
	ifTypeFastEthernetT   = 62
	ifTypeFastEthernetFx  = 69
	ifTypeGigabitEthernet = 117
)

func utf16Text(value *uint16) string {
	if value == nil {
		return ""
	}
	return windows.UTF16PtrToString(value)
}

// virtualAdapter keeps Hyper-V/VPN/loopback pseudo adapters from making an
// unplugged machine look wired. Physical USB and dock Ethernet still count.
func virtualAdapter(description string) bool {
	for _, marker := range []string{
		"virtual", "hyper-v", "vmware", "virtualbox", "loopback", "tap-", "tap ",
		"vpn", "wintun", "wireguard", "teredo", "isatap", "bluetooth", "虚拟",
	} {
		if strings.Contains(description, marker) {
			return true
		}
	}
	return false
}

// wiredLink reports a physical Ethernet adapter whose link is up. It does not
// require an IP address: PPPoE/802.1X portals can be reachable before DHCP.
func wiredLink() (string, bool) {
	const flags = windows.GAA_FLAG_SKIP_ANYCAST | windows.GAA_FLAG_SKIP_MULTICAST | windows.GAA_FLAG_SKIP_DNS_SERVER
	size := uint32(16 << 10)
	for attempt := 0; attempt < 3; attempt++ {
		buffer := make([]byte, size)
		addresses := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buffer[0]))
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, flags, 0, addresses, &size)
		if errors.Is(err, windows.ERROR_BUFFER_OVERFLOW) {
			continue
		}
		if err != nil {
			return "", false
		}
		for item := addresses; item != nil; item = item.Next {
			if item.OperStatus != windows.IfOperStatusUp || item.PhysicalAddressLength == 0 {
				continue
			}
			switch item.IfType {
			case windows.IF_TYPE_ETHERNET_CSMACD, ifTypeFastEthernetT, ifTypeFastEthernetFx, ifTypeGigabitEthernet:
			default:
				continue
			}
			description := strings.ToLower(utf16Text(item.Description))
			if virtualAdapter(description) {
				continue
			}
			name := utf16Text(item.FriendlyName)
			if name == "" {
				name = description
			}
			return name, true
		}
		return "", false
	}
	return "", false
}

// networkAvailable is used by the portal probe loop: a wired run must stop if
// the cable is unplugged instead of silently falling back to Wi-Fi.
func networkAvailable(p stored) bool {
	if p.wired() {
		_, ok := wiredLink()
		return ok
	}
	return matchingSSID(p.SSID)
}

// ensureNetwork waits briefly for the configured link, so plugging the cable
// right before a scheduled check still succeeds.
func ensureNetwork(ctx context.Context, p stored, reconnect bool) error {
	if !p.wired() {
		return ensureWiFi(ctx, p.SSID, reconnect)
	}
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, ok := wiredLink(); ok {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return errors.New("请先插好网线并启用以太网")
		case <-ticker.C:
		}
	}
}
