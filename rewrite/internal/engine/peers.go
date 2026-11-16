package engine

import "strings"

// Saved peers are addresses the user connected to successfully. A device can
// change address when its DHCP lease is renewed, when it switches between
// Wi-Fi and Ethernet, or when a VPN adapter appears. Older builds appended
// every successful address and never removed the previous one, so the device
// overview slowly filled with rows for addresses that no longer answered and
// looked like extra "ghost" devices. These helpers keep exactly one canonical
// address per device id.

func ensurePeerMaps(c *Config) {
	if c.DeviceIDs == nil {
		c.DeviceIDs = map[string]string{}
	}
	if c.DeviceNames == nil {
		c.DeviceNames = map[string]string{}
	}
	if c.PeerPins == nil {
		c.PeerPins = map[string]string{}
	}
	if c.PeerSeen == nil {
		c.PeerSeen = map[string]float64{}
	}
}

// SavePeer records one successfully authenticated peer address, collapsing
// earlier addresses of the same device. Callers must hold Service.Mu.
func (c *Config) SavePeer(address, id, name string, at float64) (changed bool) {
	address = strings.TrimSpace(address)
	if c == nil || address == "" {
		return false
	}
	ensurePeerMaps(c)
	if id != "" {
		for i := 0; i < len(c.Peers); {
			other := c.Peers[i]
			if other != address && c.DeviceIDs[other] == id {
				c.migratePeerAddress(other, address, id)
				c.Peers = append(c.Peers[:i], c.Peers[i+1:]...)
				changed = true
				continue
			}
			i++
		}
	}
	found := false
	for _, peer := range c.Peers {
		if peer == address {
			found = true
			break
		}
	}
	if !found {
		c.Peers = append(c.Peers, address)
		changed = true
	}
	if id != "" && c.DeviceIDs[address] != id {
		c.DeviceIDs[address] = id
		changed = true
	}
	if name != "" && c.DeviceNames[address] != name {
		c.DeviceNames[address] = name
		changed = true
	}
	if at > c.PeerSeen[address] {
		c.PeerSeen[address] = at
		changed = true
	}
	if c.dedupeFavorites() {
		changed = true
	}
	return changed
}

// NormalizeSavedPeers repairs history written by earlier builds. Duplicate
// addresses and addresses that were never authenticated are dropped, and a
// device that changed address over time keeps only its newest known address.
func NormalizeSavedPeers(c *Config) (changed bool) {
	if c == nil {
		return false
	}
	ensurePeerMaps(c)
	order := make([]string, 0, len(c.Peers))
	seen := make(map[string]struct{}, len(c.Peers))
	for _, raw := range c.Peers {
		address := strings.TrimSpace(raw)
		if address == "" {
			changed = true
			continue
		}
		if _, ok := seen[address]; ok {
			changed = true
			continue
		}
		seen[address] = struct{}{}
		// An address without a recorded device id was never authenticated in
		// this data directory unless a certificate pin proves an older pairing.
		// Such entries can only render as "从未连接" rows that cannot be dialed
		// with a trusted certificate.
		if c.DeviceIDs[address] == "" && c.PeerPins[address] == "" {
			changed = true
			continue
		}
		order = append(order, address)
	}
	kept := make([]string, 0, len(order))
	index := make(map[string]int, len(order))
	keptSeen := make(map[string]struct{}, len(order))
	for _, address := range order {
		if _, ok := keptSeen[address]; ok {
			changed = true
			continue
		}
		id := c.DeviceIDs[address]
		if id == "" {
			keptSeen[address] = struct{}{}
			kept = append(kept, address)
			continue
		}
		if at, ok := index[id]; ok {
			current := kept[at]
			// Legacy configs recorded no timestamps; they appended addresses in
			// chronological order, so on a tie the later entry is the newer one.
			if c.PeerSeen[address] >= c.PeerSeen[current] {
				c.migratePeerAddress(current, address, id)
				kept[at] = address
			} else {
				c.migratePeerAddress(address, current, id)
			}
			changed = true
			continue
		}
		index[id] = len(kept)
		keptSeen[address] = struct{}{}
		kept = append(kept, address)
	}
	if len(kept) != len(c.Peers) {
		changed = true
	}
	c.Peers = kept
	if c.dedupeFavorites() {
		changed = true
	}
	return changed
}

// ForgetPeer removes an address and every other saved address of the same
// device, together with the trust, name and favorite entries that referred to
// them. Callers must hold Service.Mu.
func (c *Config) ForgetPeer(address, id string) (changed bool) {
	address = strings.TrimSpace(address)
	if c == nil || address == "" {
		return false
	}
	ensurePeerMaps(c)
	if id == "" {
		id = c.DeviceIDs[address]
	}
	removed := map[string]bool{address: true}
	kept := make([]string, 0, len(c.Peers))
	for _, candidate := range c.Peers {
		if removed[candidate] || (id != "" && c.DeviceIDs[candidate] == id) {
			removed[candidate] = true
			changed = true
			continue
		}
		kept = append(kept, candidate)
	}
	for gone := range removed {
		delete(c.DeviceIDs, gone)
		delete(c.DeviceNames, gone)
		delete(c.PeerPins, gone)
		delete(c.PeerSeen, gone)
	}
	c.Peers = kept
	if id != "" {
		delete(c.PeerPins, "id:"+id)
	}
	favorites := c.Favorites[:0]
	for _, value := range c.Favorites {
		if removed[value] || (id != "" && value == "id:"+id) {
			changed = true
			continue
		}
		favorites = append(favorites, value)
	}
	c.Favorites = favorites
	return changed
}

// migratePeerAddress moves the trust and presentation metadata of an obsolete
// address to its replacement, so collapsing a DHCP change never loses it.
func (c *Config) migratePeerAddress(from, to, id string) {
	if from == "" || to == "" || from == to {
		return
	}
	if name, ok := c.DeviceNames[from]; ok {
		if c.DeviceNames[to] == "" {
			c.DeviceNames[to] = name
		}
		delete(c.DeviceNames, from)
	}
	if pin := c.PeerPins[from]; pin != "" {
		if c.PeerPins[to] == "" {
			c.PeerPins[to] = pin
		}
		delete(c.PeerPins, from)
	}
	if seen := c.PeerSeen[from]; seen > c.PeerSeen[to] {
		c.PeerSeen[to] = seen
	}
	delete(c.PeerSeen, from)
	delete(c.DeviceIDs, from)
	if id == "" {
		id = c.DeviceIDs[to]
	}
	for i, value := range c.Favorites {
		if value == from {
			if id != "" {
				c.Favorites[i] = "id:" + id
			} else {
				c.Favorites[i] = to
			}
		}
	}
	for key, profile := range c.AutoSync {
		if profile.PeerID == id || (profile.PeerID == "" && profile.PeerAddress == from) {
			if profile.PeerAddress == from {
				profile.PeerAddress = to
				c.AutoSync[key] = profile
			}
		}
	}
}

func (c *Config) dedupeFavorites() (changed bool) {
	if len(c.Favorites) < 2 {
		return false
	}
	original := len(c.Favorites)
	seen := make(map[string]struct{}, original)
	kept := c.Favorites[:0]
	for _, raw := range c.Favorites {
		value := strings.TrimSpace(raw)
		if value == "" {
			changed = true
			continue
		}
		if _, ok := seen[value]; ok {
			changed = true
			continue
		}
		seen[value] = struct{}{}
		kept = append(kept, value)
	}
	c.Favorites = kept
	if len(kept) != original {
		changed = true
	}
	return changed
}
