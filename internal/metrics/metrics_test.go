package metrics

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shirou/gopsutil/v3/host"
)

func TestFormatBytes(t *testing.T) {
	const (
		gb = 1024 * 1024 * 1024
		tb = 1024 * gb
	)
	tests := []struct {
		want string
		n    uint64
	}{
		{"512 MB", 512 * 1024 * 1024},
		{"1.5 GB", 1536 * 1024 * 1024},
		{"40 GB", 40 * gb},
		{"2.0 TB", 2 * tb},
		{"1.5 TB", 3 * tb / 2},
	}
	for _, tt := range tests {
		if got := formatBytes(tt.n); got != tt.want {
			t.Errorf("formatBytes(%d) = %q; want %q", tt.n, got, tt.want)
		}
	}
}

func TestParseMountPoints(t *testing.T) {
	data := []byte("36 35 98:0 / / rw - ext4 /dev/root rw\n" +
		"40 36 8:1 / /mnt/my\\040disk rw - ext4 /dev/sdb1 rw\n")
	got := parseMountPoints(data)
	if _, ok := got["/"]; !ok {
		t.Fatal("missing root mount")
	}
	if _, ok := got["/mnt/my disk"]; !ok {
		t.Fatalf("escaped mount missing: %v", got)
	}
}

func TestSetDisks_RootAndUnavailable(t *testing.T) {
	c := NewCollector(10, nil)
	c.SetDisks("Root", []ExtraDisk{
		{Name: "RootDup", Path: "/"},
		{Name: "Shm", Path: "/dev/shm"},
		{Name: "Missing", Path: "/no/such/homeland-disk"},
		{Name: "Plain", Path: t.TempDir()},
	})
	m := c.Get()
	if m.DiskLabel != "Root" {
		t.Errorf("label = %q; want Root", m.DiskLabel)
	}
	if !m.DiskAvailable {
		t.Fatal("root disk should be available")
	}
	if len(m.ExtraDisks) != 3 {
		t.Fatalf("extra disks = %d; want 3 (root path skipped)", len(m.ExtraDisks))
	}
	if m.ExtraDisks[0].Name != "Shm" || !m.ExtraDisks[0].Available {
		t.Errorf("shm disk = %+v; want available", m.ExtraDisks[0])
	}
	if m.ExtraDisks[0].TotalFormatted == "" || !strings.Contains(m.ExtraDisks[0].TotalFormatted, "B") {
		t.Errorf("shm size = %q", m.ExtraDisks[0].TotalFormatted)
	}
	for _, d := range m.ExtraDisks[1:] {
		if d.Available {
			t.Errorf("%s should be unavailable", d.Name)
		}
	}
}

func TestSetDisks_DefaultLabel(t *testing.T) {
	c := NewCollector(10, nil)
	if c.Get().DiskLabel != "Disk" {
		t.Fatalf("label = %q; want Disk", c.Get().DiskLabel)
	}
	c.SetDisks("", nil)
	if c.Get().DiskLabel != "Disk" {
		t.Errorf("empty label = %q; want Disk", c.Get().DiskLabel)
	}
}

func TestSampleExtraDisk_NotMount(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "child"), 0o755); err != nil {
		t.Fatal(err)
	}
	mounts, err := readMountPoints()
	if err != nil {
		t.Fatal(err)
	}
	got := sampleExtraDisk(ExtraDisk{Name: "Plain", Path: dir}, mounts, nil)
	if got.Available {
		t.Fatal("a plain directory must be unavailable")
	}
}

func TestCPUTemperatureSelection(t *testing.T) {
	v, ok := cpuTemperature([]host.TemperatureStat{{SensorKey: "coretemp_package", Temperature: 68}, {SensorKey: "coretemp_core", Temperature: 72}, {SensorKey: "nvme", Temperature: 95}, {SensorKey: "k10temp_tctl", Temperature: 0}})
	if !ok || v != 72 {
		t.Fatalf("%v %v", v, ok)
	}
	if _, ok := cpuTemperature([]host.TemperatureStat{{SensorKey: "nvme", Temperature: 50}}); ok {
		t.Fatal("disk incorrectly treated as CPU")
	}
}
