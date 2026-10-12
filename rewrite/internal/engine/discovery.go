package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"golang.org/x/sys/windows"
	"math"
	"net"
	"strconv"
	"syscall"
	"time"
)

func canonical(v any) []byte {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.Encode(v)
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}
func (s *Service) discovery() {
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
		s.emit("log", "自动发现不可用，可手动连接")
		return
	}
	udp := conn.(*net.UDPConn)
	s.UDP = udp
	defer udp.Close()
	last := time.Time{}
	replies := map[string]time.Time{}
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
			return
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
			continue
		}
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
		if e != nil || te != nil || math.IsNaN(stamp) || math.IsInf(stamp, 0) || id == s.Config.ID || id == "" || len(id) > 64 || name == "" || len(name) > 240 || port < 1024 || port > 65535 || stamp < Now()-20 || stamp > Now()+20 {
			continue
		}
		verified := MAC(s.Key, string(canonical(msg))) == wire.MAC
		s.Mu.Lock()
		p := s.Peers[id]
		p.ID = id
		p.Name = name
		p.Host = addr.IP.String()
		p.Port = port
		p.Address = net.JoinHostPort(p.Host, strconv.Itoa(port))
		p.Seen = Now()
		p.Verified = verified
		s.Peers[id] = p
		s.Mu.Unlock()
		s.emit("devices", nil)
		reply, _ := msg["reply"].(bool)
		if !reply && time.Since(replies[p.Host]) > 2*time.Second {
			udp.WriteToUDP(packet(true), &net.UDPAddr{IP: addr.IP, Port: DiscoveryPort})
			replies[p.Host] = time.Now()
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
