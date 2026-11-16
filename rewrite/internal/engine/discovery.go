package engine

import (
	"bytes"
	"crypto/hmac"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

const (
	maxDiscoveredPeers = 512
	maxDiscoveryHosts  = 512
	discoveryRateLimit = 250 * time.Millisecond
	// Discovery announcements carry a timestamp for replay protection.
	// Machines that resumed from sleep, dual-boot laptops and phones can be
	// tens of seconds off. The authenticated API already tolerates 120s, so a
	// tighter discovery window only made those hosts silently undiscoverable.
	discoveryClockSkew = 120 * time.Second
	// Discovered peers are a live cache, not the saved device list. Entries
	// that are not being heard anymore must expire, otherwise every device id
	// ever seen (including reinstalled copies that got a new id) stays in the
	// overview forever.
	unverifiedPeerTTL = 60 * time.Second
	verifiedPeerTTL   = 5 * time.Minute
)

// discoveryStampFresh bounds the announcement timestamp against local time.
func discoveryStampFresh(stamp, now float64) bool {
	delta := stamp - now
	if math.IsNaN(delta) || math.IsInf(delta, 0) {
		return false
	}
	return delta >= -discoveryClockSkew.Seconds() && delta <= discoveryClockSkew.Seconds()
}

// peerExpired reports whether a discovered peer has been silent long enough to
// drop. A connected peer is kept: the app heartbeat refreshes Seen every few
// seconds while its link is alive.
func peerExpired(p Peer, now float64) bool {
	if p.Connected || p.Seen <= 0 {
		return false
	}
	ttl := verifiedPeerTTL
	if !p.Verified {
		ttl = unverifiedPeerTTL
	}
	return now-p.Seen > ttl.Seconds()
}

var localAddressCache struct {
	sync.Mutex
	at     time.Time
	values map[string]bool
}

// IsLocalHost reports whether host is one of this machine's own addresses. A
// second copy of the app started from another data directory would otherwise be
// listed as a device. Matching name and port instead could hide a real device
// that happens to share them.
func IsLocalHost(host string) bool {
	ip := net.ParseIP(strings.TrimSpace(host))
	if ip == nil {
		return false
	}
	if ip.IsLoopback() {
		return true
	}
	ip = ip.To4()
	if ip == nil {
		return false
	}
	key := ip.String()
	localAddressCache.Lock()
	defer localAddressCache.Unlock()
	if localAddressCache.values == nil || time.Since(localAddressCache.at) > 10*time.Second {
		values := map[string]bool{}
		if interfaces, err := net.Interfaces(); err == nil {
			for _, iface := range interfaces {
				addresses, err := iface.Addrs()
				if err != nil {
					continue
				}
				for _, address := range addresses {
					var candidate net.IP
					switch value := address.(type) {
					case *net.IPNet:
						candidate = value.IP
					case *net.IPAddr:
						candidate = value.IP
					}
					if v4 := candidate.To4(); v4 != nil {
						values[v4.String()] = true
					}
				}
			}
		}
		localAddressCache.values = values
		localAddressCache.at = time.Now()
	}
	return localAddressCache.values[key]
}

func acceptDiscoveryHost(seen map[string]time.Time, host string, now time.Time) bool {
	if previous, ok := seen[host]; ok {
		if now.Sub(previous) < discoveryRateLimit {
			return false
		}
	} else if len(seen) >= maxDiscoveryHosts {
		for address, previous := range seen {
			if now.Sub(previous) > time.Minute {
				delete(seen, address)
			}
		}
		if len(seen) >= maxDiscoveryHosts {
			return false
		}
	}
	seen[host] = now
	return true
}

func makeDiscoveredPeerRoom(peers map[string]Peer, id string) bool {
	if _, exists := peers[id]; exists || len(peers) < maxDiscoveredPeers {
		return true
	}
	victim := ""
	oldest := math.Inf(1)
	for candidateID, peer := range peers {
		if !peer.Verified && !peer.Connected && peer.Seen < oldest {
			victim = candidateID
			oldest = peer.Seen
		}
	}
	if victim == "" {
		return false
	}
	delete(peers, victim)
	return true
}

func canonical(v any) []byte {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.Encode(v)
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

// discovery keeps the UDP announcer alive. Binding can fail transiently: the
// previous instance may still own the port, a firewall may briefly block it, or
// a second copy could be running. The old implementation gave up for the whole
// session, after which only manual connections worked. Retry with a bounded
// backoff instead.
func (s *Service) discovery() {
	backoff := 5 * time.Second
	for {
		if s.ctx.Err() != nil {
			return
		}
		err := s.discoveryLoop()
		if s.ctx.Err() != nil {
			return
		}
		s.emit("log", "自动发现暂不可用，将自动重试："+err.Error())
		select {
		case <-s.ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < time.Minute {
			backoff *= 2
		}
	}
}

func (s *Service) discoveryLoop() error {
	lc := net.ListenConfig{Control: func(network, address string, raw syscall.RawConn) error {
		var err error
		raw.Control(func(fd uintptr) {
			err = windows.SetsockoptInt(windows.Handle(fd), windows.SOL_SOCKET, windows.SO_REUSEADDR, 1)
			if err == nil {
				err = windows.SetsockoptInt(windows.Handle(fd), windows.SOL_SOCKET, windows.SO_BROADCAST, 1)
			}
		})
		return err
	}}
	conn, e := lc.ListenPacket(s.ctx, "udp4", fmt.Sprintf(":%d", DiscoveryPort))
	if e != nil {
		return e
	}
	udp := conn.(*net.UDPConn)
	s.Mu.Lock()
	s.UDP = udp
	s.Mu.Unlock()
	defer func() {
		udp.Close()
		s.Mu.Lock()
		if s.UDP == udp {
			s.UDP = nil
		}
		s.Mu.Unlock()
	}()
	last := time.Time{}
	replies := map[string]time.Time{}
	lastPacket := map[string]time.Time{}
	packet := func(reply bool) []byte {
		s.Mu.Lock()
		msg := map[string]any{"id": s.Config.ID, "name": s.Config.Name, "port": s.Port(), "time": Now()}
		s.Mu.Unlock()
		if reply {
			msg["reply"] = true
		}
		return canonical(map[string]any{"data": msg, "mac": MAC(s.Key, string(canonical(msg)))})
	}
	buf := make([]byte, 8192)
	for {
		select {
		case <-s.ctx.Done():
			return nil
		default:
		}
		if time.Since(last) > 3*time.Second {
			s.Mu.Lock()
			saved := append([]string{}, s.Config.Peers...)
			s.Mu.Unlock()
			message := packet(false)
			for _, target := range discoveryTargets(saved) {
				udp.WriteToUDP(message, &net.UDPAddr{IP: target, Port: DiscoveryPort})
			}
			last = time.Now()
		}
		udp.SetReadDeadline(time.Now().Add(time.Second))
		n, addr, e := udp.ReadFromUDP(buf)
		if e != nil {
			if s.ctx.Err() != nil {
				return nil
			}
			// A read timeout is the normal way to check for cancellation. Keep
			// listening for anything else (Windows also reports ICMP
			// port-unreachable as a connection reset on the next receive).
			continue
		}
		host := addr.IP.String()
		var wire struct {
			Data json.RawMessage `json:"data"`
			MAC  string          `json:"mac"`
		}
		if json.Unmarshal(buf[:n], &wire) != nil {
			continue
		}
		var msg map[string]any
		decoder := json.NewDecoder(bytes.NewReader(wire.Data))
		decoder.UseNumber()
		if decoder.Decode(&msg) != nil {
			continue
		}
		id, _ := msg["id"].(string)
		name, _ := msg["name"].(string)
		portNumber, _ := msg["port"].(json.Number)
		timeNumber, _ := msg["time"].(json.Number)
		port, e := strconv.Atoi(string(portNumber))
		stamp, te := strconv.ParseFloat(string(timeNumber), 64)
		if e != nil || te != nil || math.IsNaN(stamp) || math.IsInf(stamp, 0) || id == s.Config.ID || id == "" || len(id) > 64 || name == "" || len(name) > 240 || port < 1024 || port > 65535 || !discoveryStampFresh(stamp, Now()) {
			continue
		}
		if !acceptDiscoveryHost(lastPacket, host, time.Now()) {
			continue
		}
		mac, macErr := hex.DecodeString(wire.MAC)
		if macErr != nil || len(mac) != 32 {
			continue
		}
		wantMAC, _ := hex.DecodeString(MAC(s.Key, string(canonical(msg))))
		verified := hmac.Equal(wantMAC, mac)
		s.Mu.Lock()
		p := s.Peers[id]
		if !verified && p.Verified {
			s.Mu.Unlock()
			reply, _ := msg["reply"].(bool)
			if !reply && time.Since(replies[host]) > 2*time.Second {
				udp.WriteToUDP(packet(true), &net.UDPAddr{IP: addr.IP, Port: DiscoveryPort})
				replies[host] = time.Now()
			}
			continue
		}
		if !makeDiscoveredPeerRoom(s.Peers, id) {
			s.Mu.Unlock()
			continue
		}
		nowSeen := Now()
		p.ID = id
		p.Name = name
		// A multi-homed device can announce from several interfaces, and the
		// last packet is not always the address that actually works. While a
		// live connection proves a working address, keep it; after the link is
		// gone the newest announcement takes over again.
		if p.Host == host || p.Address == "" || !p.Connected || nowSeen-p.ConnectionSeen > 12 {
			address := net.JoinHostPort(host, strconv.Itoa(port))
			if address != p.Address || p.AddressSeen <= 0 {
				p.AddressSeen = nowSeen
			}
			p.Host = host
			p.Port = port
			p.Address = address
		}
		p.Seen = nowSeen
		p.Verified = verified
		s.Peers[id] = p
		s.Mu.Unlock()
		s.emit("devices", nil)
		reply, _ := msg["reply"].(bool)
		if !reply && time.Since(replies[p.Host]) > 2*time.Second {
			udp.WriteToUDP(packet(true), &net.UDPAddr{IP: addr.IP, Port: DiscoveryPort})
			replies[p.Host] = time.Now()
		}
		if len(replies) > maxDiscoveryHosts {
			for address, sent := range replies {
				if time.Since(sent) > time.Minute {
					delete(replies, address)
				}
			}
		}
	}
}

func discoveryTargets(saved []string) []net.IP {
	targets := map[string]net.IP{net.IPv4bcast.String(): net.IPv4bcast}
	interfaces, _ := net.Interfaces()
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, _ := iface.Addrs()
		for _, address := range addresses {
			network, ok := address.(*net.IPNet)
			if !ok {
				continue
			}
			ip := network.IP.To4()
			if ip == nil || len(network.Mask) != 4 {
				continue
			}
			broadcast := make(net.IP, 4)
			for i := range broadcast {
				broadcast[i] = ip[i] | ^network.Mask[i]
			}
			targets[broadcast.String()] = broadcast
		}
	}
	for _, address := range saved {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			host = address
		}
		ip := net.ParseIP(host)
		if ip != nil && ip.To4() != nil {
			targets[ip.String()] = ip
		}
	}
	result := []net.IP{}
	for _, target := range targets {
		result = append(result, target)
	}
	return result
}

// availableNetworkPaths advertises only usable, non-loopback IPv4 interfaces.
// The peer still has to probe and authenticate every candidate before it can
// be used for file data; this list is discovery metadata, not an authorization.
func availableNetworkPaths() []NetworkPath {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	paths := make([]NetworkPath, 0, len(interfaces))
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		// VPN, WSL, Hyper-V and bridge adapters often advertise enormous
		// synthetic link speeds and are not independent physical capacity.
		if networkNameRank(iface.Name) == 0 {
			continue
		}
		addresses, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, address := range addresses {
			network, ok := address.(*net.IPNet)
			if !ok {
				continue
			}
			ip := network.IP.To4()
			if ip == nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() {
				continue
			}
			prefix, bits := network.Mask.Size()
			if bits != 32 || prefix < 1 || prefix > 32 {
				continue
			}
			paths = append(paths, NetworkPath{
				InterfaceIndex: iface.Index,
				InterfaceName:  iface.Name,
				Address:        ip.String(),
				Prefix:         fmt.Sprintf("%s/%d", network.IP.Mask(network.Mask).To4(), prefix),
				Wireless:       wirelessInterfaceName(iface.Name) || interfaceWireless(iface.Index),
				SpeedBits:      interfaceLinkSpeed(iface.Index),
			})
		}
	}
	sort.Slice(paths, func(i, j int) bool {
		if paths[i].InterfaceIndex != paths[j].InterfaceIndex {
			return paths[i].InterfaceIndex < paths[j].InterfaceIndex
		}
		return paths[i].Address < paths[j].Address
	})
	if len(paths) > maxMultipathInterfaces {
		paths = paths[:maxMultipathInterfaces]
	}
	return paths
}
