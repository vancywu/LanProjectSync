//go:build darwin

package engine

/*
#include <sys/types.h>
#include <sys/socket.h>
#include <sys/ioctl.h>
#include <ifaddrs.h>
#include <net/if.h>
#include <net/if_dl.h>
#include <net/if_media.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

static int lps_if_wireless(const char *ifname) {
	if (!ifname || !ifname[0]) {
		return 0;
	}
	int fd = socket(AF_INET, SOCK_DGRAM, 0);
	if (fd < 0) {
		return 0;
	}
	struct ifmediareq ifmr;
	memset(&ifmr, 0, sizeof(ifmr));
	strlcpy(ifmr.ifm_name, ifname, sizeof(ifmr.ifm_name));
	int rc = ioctl(fd, SIOCGIFMEDIA, &ifmr);
	close(fd);
	if (rc < 0) {
		return 0;
	}
	if (IFM_TYPE(ifmr.ifm_current) == IFM_IEEE80211 || IFM_TYPE(ifmr.ifm_active) == IFM_IEEE80211) {
		return 1;
	}
	return 0;
}

static uint64_t lps_if_baudrate(const char *ifname) {
	if (!ifname || !ifname[0]) {
		return 0;
	}
	struct ifaddrs *ifap = NULL;
	if (getifaddrs(&ifap) != 0 || !ifap) {
		return 0;
	}
	uint64_t rate = 0;
	for (struct ifaddrs *p = ifap; p != NULL; p = p->ifa_next) {
		if (!p->ifa_name || !p->ifa_addr || !p->ifa_data) {
			continue;
		}
		if (p->ifa_addr->sa_family != AF_LINK) {
			continue;
		}
		if (strcmp(p->ifa_name, ifname) != 0) {
			continue;
		}
		rate = (uint64_t)((struct if_data *)p->ifa_data)->ifi_baudrate;
		break;
	}
	freeifaddrs(ifap);
	return rate;
}
*/
import "C"

import (
	"math"
	"net"
	"unsafe"
)

func interfaceLinkSpeed(index int) int64 {
	if index <= 0 {
		return 0
	}
	iface, err := net.InterfaceByIndex(index)
	if err != nil || iface.Name == "" {
		return 0
	}
	cName := C.CString(iface.Name)
	rate := uint64(C.lps_if_baudrate(cName))
	C.free(unsafe.Pointer(cName))
	if rate == 0 || rate > math.MaxInt64 {
		return 0
	}
	return int64(rate)
}

func interfaceWireless(index int) bool {
	if index <= 0 {
		return false
	}
	iface, err := net.InterfaceByIndex(index)
	if err != nil || iface.Name == "" {
		return false
	}
	cName := C.CString(iface.Name)
	wireless := C.lps_if_wireless(cName) != 0
	C.free(unsafe.Pointer(cName))
	return wireless
}
