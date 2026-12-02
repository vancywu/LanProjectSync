// Package hostinfo exposes a compact, read-only snapshot of the local machine
// for the LAN peer monitor panel. It intentionally samples on demand and keeps
// only the previous counters in memory, so an idle application performs no
// periodic work of its own.
package hostinfo

import (
	"runtime"
	"sort"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/mem"
	psnet "github.com/shirou/gopsutil/v4/net"
	"github.com/shirou/gopsutil/v4/process"
)

func ratePerSecond(after, before uint64, elapsed float64) float64 {
	if elapsed <= 0 || after < before {
		return 0
	}
	return float64(after-before) / elapsed
}

type Host struct {
	Name     string  `json:"name"`
	OS       string  `json:"os"`
	Platform string  `json:"platform"`
	Version  string  `json:"version"`
	Kernel   string  `json:"kernel"`
	Arch     string  `json:"arch"`
	Uptime   uint64  `json:"uptime"`
	BootTime uint64  `json:"boot_time"`
	Timezone string  `json:"timezone"`
	Offset   int     `json:"offset"`
	CPUModel string  `json:"cpu_model"`
	Cores    int     `json:"cores"`
	Threads  int     `json:"threads"`
	MHz      float64 `json:"mhz"`
	Memory   uint64  `json:"memory"`
}

type CPU struct {
	Percent float64   `json:"percent"`
	PerCore []float64 `json:"per_core"`
	User    float64   `json:"user"`
	System  float64   `json:"system"`
	Idle    float64   `json:"idle"`
	Model   string    `json:"model"`
	Cores   int       `json:"cores"`
	Threads int       `json:"threads"`
	MHz     float64   `json:"mhz"`
}

type Memory struct {
	Total       uint64  `json:"total"`
	Used        uint64  `json:"used"`
	Free        uint64  `json:"free"`
	Available   uint64  `json:"available"`
	Cached      uint64  `json:"cached"`
	Percent     float64 `json:"percent"`
	SwapTotal   uint64  `json:"swap_total"`
	SwapUsed    uint64  `json:"swap_used"`
	SwapPercent float64 `json:"swap_percent"`
}

type Interface struct {
	Name         string  `json:"name"`
	Up           bool    `json:"up"`
	Speed        uint64  `json:"speed"`
	UploadRate   float64 `json:"upload_rate"`
	DownloadRate float64 `json:"download_rate"`
	Sent         uint64  `json:"sent"`
	Recv         uint64  `json:"recv"`
}

type Network struct {
	UploadRate   float64     `json:"upload_rate"`
	DownloadRate float64     `json:"download_rate"`
	Sent         uint64      `json:"sent"`
	Recv         uint64      `json:"recv"`
	Interfaces   []Interface `json:"interfaces"`
}

type Disk struct {
	Mount     string  `json:"mount"`
	Device    string  `json:"device"`
	FSType    string  `json:"fstype"`
	Total     uint64  `json:"total"`
	Used      uint64  `json:"used"`
	Free      uint64  `json:"free"`
	Percent   float64 `json:"percent"`
	ReadRate  float64 `json:"read_rate"`
	WriteRate float64 `json:"write_rate"`
}

type Process struct {
	PID     int32   `json:"pid"`
	Name    string  `json:"name"`
	User    string  `json:"user"`
	CPU     float64 `json:"cpu"`
	Memory  float32 `json:"memory"`
	RSS     uint64  `json:"rss"`
	Command string  `json:"command"`
}

type Report struct {
	Time      int64     `json:"time"`
	Host      Host      `json:"host"`
	CPU       CPU       `json:"cpu"`
	Memory    Memory    `json:"memory"`
	Network   Network   `json:"network"`
	Disks     []Disk    `json:"disks"`
	Processes []Process `json:"processes"`
}

type sample struct {
	at      time.Time
	cpu     map[string]cpu.TimesStat
	net     map[string]psnet.IOCountersStat
	disk    map[string]disk.IOCountersStat
	procs   map[int32]float64
	perCore []float64
	user    float64
	system  float64
	idle    float64
}

var (
	mu        sync.Mutex
	prev      *sample
	metaMu    sync.Mutex
	metaAt    time.Time
	meta      Host
	metaCPU   CPU
	procMu    sync.Mutex
	procAt    time.Time
	procCache []Process
)

// Snapshot never returns a hard failure: each card can be empty when the
// platform does not expose a counter. The caller should still handle an error
// from a completely unsupported platform.
func Snapshot() (Report, error) {
	now := time.Now()
	s := Report{Time: now.Unix(), Disks: []Disk{}, Processes: []Process{}}
	metaMu.Lock()
	if metaAt.IsZero() || now.Sub(metaAt) > 30*time.Second {
		meta = readHost()
		metaCPU = readCPU()
		metaAt = now
	}
	s.Host = meta
	s.CPU = metaCPU
	metaMu.Unlock()
	s.Memory = readMemory()

	mu.Lock()
	defer mu.Unlock()
	cur := &sample{at: now, cpu: map[string]cpu.TimesStat{}, net: map[string]psnet.IOCountersStat{}, disk: map[string]disk.IOCountersStat{}, procs: map[int32]float64{}}
	if prev != nil {
		// The process list is cached for eight seconds, but prev is replaced on
		// every snapshot. Carry the last CPU totals forward or the next refresh
		// would diff against an empty map and report 0% for every process.
		for pid, total := range prev.procs {
			cur.procs[pid] = total
		}
	}
	if items, err := cpu.Times(true); err == nil {
		for _, item := range items {
			cur.cpu[item.CPU] = item
		}
	}
	if s.CPU.PerCore == nil {
		s.CPU.PerCore = []float64{}
	}
	if p, err := cpu.Percent(0, true); err == nil {
		s.CPU.PerCore = p
		if len(p) > 0 {
			var sum float64
			for _, value := range p {
				sum += value
			}
			s.CPU.Percent = sum / float64(len(p))
		}
	}
	if len(s.CPU.PerCore) > 0 {
		var total float64
		for _, value := range s.CPU.PerCore {
			total += value
		}
		s.CPU.Percent = total / float64(len(s.CPU.PerCore))
	}
	if total, err := cpu.Times(false); err == nil && len(total) > 0 {
		t := total[0]
		all := t.User + t.System + t.Idle + t.Nice + t.Iowait + t.Irq + t.Softirq + t.Steal + t.Guest + t.GuestNice
		if all > 0 {
			s.CPU.User = t.User / all * 100
			s.CPU.System = t.System / all * 100
			s.CPU.Idle = t.Idle / all * 100
		}
	}

	if items, err := psnet.IOCounters(true); err == nil {
		visible := make([]psnet.IOCountersStat, 0, len(items))
		for _, item := range items {
			if includeHostInterface(item.Name) {
				visible = append(visible, item)
			}
		}
		for _, item := range visible {
			cur.net[item.Name] = item
		}
		if prev != nil {
			elapsed := now.Sub(prev.at).Seconds()
			if elapsed > 0.2 {
				for _, item := range visible {
					if before, ok := prev.net[item.Name]; ok {
						up := ratePerSecond(item.BytesSent, before.BytesSent, elapsed)
						down := ratePerSecond(item.BytesRecv, before.BytesRecv, elapsed)
						if up < 0 {
							up = 0
						}
						if down < 0 {
							down = 0
						}
						s.Network.UploadRate += up
						s.Network.DownloadRate += down
						s.Network.Interfaces = append(s.Network.Interfaces, Interface{Name: item.Name, Up: true, Speed: 0, UploadRate: up, DownloadRate: down, Sent: item.BytesSent, Recv: item.BytesRecv})
					}
				}
			}
		}
		s.Network.Sent = 0
		s.Network.Recv = 0
		for _, item := range visible {
			s.Network.Sent += item.BytesSent
			s.Network.Recv += item.BytesRecv
		}
	}
	if s.Network.Interfaces == nil {
		s.Network.Interfaces = []Interface{}
	}

	s.Disks = readDisks(now, cur, prev)

	procMu.Lock()
	if time.Since(procAt) > 8*time.Second || len(procCache) == 0 {
		if procs, err := process.Processes(); err == nil {
			elapsed := 0.0
			if !procAt.IsZero() {
				elapsed = now.Sub(procAt).Seconds()
			}
			cores := float64(runtime.NumCPU())
			handles := map[int32]*process.Process{}
			for _, p := range procs {
				item := Process{PID: p.Pid}
				if name, err := p.Name(); err == nil {
					item.Name = name
				}
				if item.Name == "" {
					continue
				}
				handles[p.Pid] = p
				if times, err := p.Times(); err == nil {
					total := times.User + times.System
					cur.procs[p.Pid] = total
					if elapsed > 0.2 && prev != nil {
						if before, ok := prev.procs[p.Pid]; ok && total >= before {
							item.CPU = (total - before) / elapsed * 100 / cores
							if item.CPU > 100 {
								item.CPU = 100
							}
						}
					}
				}
				if info, err := p.MemoryInfo(); err == nil && info != nil {
					item.RSS = info.RSS
				}
				if pct, err := p.MemoryPercent(); err == nil {
					item.Memory = pct
				}
				s.Processes = append(s.Processes, item)
			}
			sort.Slice(s.Processes, func(i, j int) bool {
				if s.Processes[i].CPU == s.Processes[j].CPU {
					return s.Processes[i].RSS > s.Processes[j].RSS
				}
				return s.Processes[i].CPU > s.Processes[j].CPU
			})
			if len(s.Processes) > 20 {
				s.Processes = s.Processes[:20]
			}
			// User and command line are comparatively expensive; only fetch them
			// for the rows the monitor actually renders.
			for i := range s.Processes {
				if i >= 12 {
					break
				}
				if p := handles[s.Processes[i].PID]; p != nil {
					if user, err := p.Username(); err == nil {
						s.Processes[i].User = user
					}
					if cmd, err := p.Cmdline(); err == nil && len(cmd) < 260 {
						s.Processes[i].Command = cmd
					}
				}
			}
			procCache = append([]Process(nil), s.Processes...)
			procAt = now
		}
	} else {
		s.Processes = append([]Process(nil), procCache...)
	}
	procMu.Unlock()
	prev = cur
	return s, nil
}

func readHost() Host {
	h := Host{OS: runtime.GOOS, Arch: runtime.GOARCH, Timezone: time.Now().Location().String()}
	if _, offset := time.Now().Zone(); offset != 0 {
		h.Offset = offset
	}
	if info, err := host.Info(); err == nil {
		h.Name = info.Hostname
		h.Platform = info.Platform
		h.Version = info.PlatformVersion
		if h.Version == "" {
			h.Version = info.KernelVersion
		}
		h.Kernel = info.KernelVersion
		h.Uptime = info.Uptime
		h.BootTime = info.BootTime
	}
	if items, err := cpu.Info(); err == nil && len(items) > 0 {
		h.CPUModel = items[0].ModelName
		h.Cores = int(items[0].Cores)
		h.Threads = runtime.NumCPU()
		h.MHz = items[0].Mhz
	}
	if h.Cores == 0 {
		if count, err := cpu.Counts(false); err == nil {
			h.Cores = count
		}
	}
	if h.Threads == 0 {
		if count, err := cpu.Counts(true); err == nil {
			h.Threads = count
		}
	}
	if memory, err := mem.VirtualMemory(); err == nil {
		h.Memory = memory.Total
	}
	return h
}

func readCPU() CPU {
	c := CPU{Cores: runtime.NumCPU(), Threads: runtime.NumCPU()}
	if items, err := cpu.Info(); err == nil && len(items) > 0 {
		c.Model = items[0].ModelName
		c.Cores = int(items[0].Cores)
		c.MHz = items[0].Mhz
	}
	if c.Cores == 0 {
		if count, err := cpu.Counts(false); err == nil && count > 0 {
			c.Cores = count
		}
	}
	if count, err := cpu.Counts(true); err == nil && count > 0 {
		c.Threads = count
	}
	return c
}

func readMemory() Memory {
	m := Memory{}
	if vm, err := mem.VirtualMemory(); err == nil {
		m.Total, m.Used, m.Free, m.Available = vm.Total, vm.Used, vm.Free, vm.Available
		m.Cached = vm.Cached
		m.Percent = vm.UsedPercent
	}
	if sw, err := mem.SwapMemory(); err == nil {
		m.SwapTotal, m.SwapUsed, m.SwapPercent = sw.Total, sw.Used, sw.UsedPercent
	}
	return m
}

func readDisks(now time.Time, cur *sample, previous *sample) []Disk {
	result := []Disk{}
	parts, err := disk.Partitions(false)
	if err != nil {
		parts = []disk.PartitionStat{}
	}
	targets := filterHostDisks(parts)
	seen := map[string]bool{}
	for _, part := range targets {
		if part.Mountpoint == "" || seen[part.Mountpoint] {
			continue
		}
		if part.Fstype == "tmpfs" || part.Fstype == "devfs" || part.Fstype == "squashfs" {
			continue
		}
		seen[part.Mountpoint] = true
		usage, err := disk.Usage(part.usagePath)
		if err != nil || usage.Total == 0 {
			continue
		}
		result = append(result, Disk{Mount: part.Mountpoint, Device: part.Device, FSType: part.Fstype, Total: usage.Total, Used: usage.Used, Free: usage.Free, Percent: usage.UsedPercent})
	}
	if io, err := disk.IOCounters(); err == nil {
		for name, item := range io {
			cur.disk[name] = item
		}
		if previous != nil {
			elapsed := now.Sub(previous.at).Seconds()
			if elapsed > 0.2 {
				for i := range result {
					name := diskIOCounterKey(result[i].Device)
					before, ok := previous.disk[name]
					after, present := cur.disk[name]
					if !ok || !present {
						continue
					}
					read := ratePerSecond(after.ReadBytes, before.ReadBytes, elapsed)
					write := ratePerSecond(after.WriteBytes, before.WriteBytes, elapsed)
					if read > 0 {
						result[i].ReadRate = read
					}
					if write > 0 {
						result[i].WriteRate = write
					}
				}
			}
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Mount < result[j].Mount })
	return result
}
