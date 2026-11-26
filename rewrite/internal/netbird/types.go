package netbird

import "net"

type Peer struct {
	Name      string `json:"name"`
	IP        string `json:"ip"`
	Connected bool   `json:"connected"`
	Relayed   bool   `json:"relayed"`
}

type View struct {
	ManagementURL       string `json:"management_url"`
	DeviceName          string `json:"device_name"`
	HasIdentity         bool   `json:"has_identity"`
	Active              bool   `json:"active"`
	Busy                bool   `json:"busy"`
	ManagementConnected bool   `json:"management_connected"`
	SignalConnected     bool   `json:"signal_connected"`
	IP                  string `json:"ip"`
	Status              string `json:"status"`
	Error               string `json:"error"`
	Peers               []Peer `json:"peers"`
	Updated             int64  `json:"updated"`
}

type ServeFunc func(net.Listener) error
