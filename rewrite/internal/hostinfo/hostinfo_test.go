package hostinfo

import "testing"

func TestSnapshotReportsUsableMachineFacts(t *testing.T) {
	first, err := Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if first.Time <= 0 {
		t.Fatal("snapshot has no timestamp")
	}
	if first.Host.Name == "" || first.Host.OS == "" || first.Host.Arch == "" {
		t.Fatalf("host facts incomplete: %+v", first.Host)
	}
	if first.Host.Cores <= 0 || first.Host.Threads <= 0 || first.Host.Memory == 0 {
		t.Fatalf("cpu/memory facts incomplete: %+v", first.Host)
	}
	if first.Memory.Total == 0 || first.Memory.Percent < 0 || first.Memory.Percent > 100 {
		t.Fatalf("memory sample invalid: %+v", first.Memory)
	}
	if first.CPU.PerCore == nil {
		t.Fatal("per-core slice is nil")
	}
	for _, value := range first.CPU.PerCore {
		if value < 0 || value > 100 {
			t.Fatalf("per-core percent out of range: %v", value)
		}
	}
	if first.CPU.Percent < 0 || first.CPU.Percent > 100 {
		t.Fatalf("cpu percent out of range: %v", first.CPU.Percent)
	}
	if len(first.Disks) == 0 {
		t.Fatal("no disks reported")
	}
	for _, disk := range first.Disks {
		if disk.Total == 0 || disk.Percent < 0 || disk.Percent > 100 {
			t.Fatalf("disk sample invalid: %+v", disk)
		}
	}

	// The second sample exercises the delta branches (CPU/network/disk rates)
	// and must remain self-consistent rather than accumulating counters.
	second, err := Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if second.Time < first.Time {
		t.Fatal("snapshot time moved backwards")
	}
	if second.Network.Recv < 0 || second.Network.Sent < 0 {
		t.Fatalf("negative network counters: %+v", second.Network)
	}
}
