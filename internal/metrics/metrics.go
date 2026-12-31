// Package metrics collects system metrics (CPU, memory, uptime) for the dashboard widgets.
package metrics

import (
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/shirou/gopsutil/v3/cpu"
	"github.com/shirou/gopsutil/v3/disk"
	"github.com/shirou/gopsutil/v3/host"
	"github.com/shirou/gopsutil/v3/mem"
)

// init ensures HOST_PROC and HOST_SYS environment variables are set before
// gopsutil initializes. This is critical for reading host metrics
// instead of container metrics when running inside Docker.
func init() {
	// Only set if the env vars are already present (from docker-compose)
	// but ensure gopsutil picks them up at package init time.
	if v := os.Getenv("HOST_PROC"); v != "" {
		log.Printf("[metrics] using HOST_PROC=%s for host metrics", v)
	}
	if v := os.Getenv("HOST_SYS"); v != "" {
		log.Printf("[metrics] using HOST_SYS=%s for host metrics", v)
	}
}

// SystemMetrics holds the latest system resource usage snapshot.
type SystemMetrics struct {
	CollectedAt     time.Time `json:"collected_at"`
	UptimeFormatted string    `json:"uptime_formatted"`
	// DiskLabel is the caption of the built-in root disk meter.
	DiskLabel string `json:"disk_label"`
	// ExtraDisks are the configured mounts shown beside the root disk.
	ExtraDisks              []DiskUsage `json:"extra_disks,omitempty"`
	CPUTemperature          float64     `json:"cpu_temperature"`
	CPUTemperatureAvailable bool        `json:"cpu_temperature_available"`
	CPUPercent              float64     `json:"cpu_percent"`
	MemoryPercent           float64     `json:"memory_percent"`
	MemoryUsedGB            float64     `json:"memory_used_gb"`
	MemoryTotalGB           float64     `json:"memory_total_gb"`
	DiskPercent             float64     `json:"disk_percent"`
	DiskUsedGB              float64     `json:"disk_used_gb"`
	DiskTotalGB             float64     `json:"disk_total_gb"`
	UptimeSeconds           uint64      `json:"uptime_seconds"`
	NumCPUs                 int         `json:"num_cpus"`
	ContainerCount          int         `json:"container_count"`
	UptimeAvailable         bool        `json:"uptime_available"`
	ContainerAvailable      bool        `json:"container_available"`
	DiskAvailable           bool        `json:"disk_available"`
}

// DiskUsage is one extra filesystem in the metrics bar.
type DiskUsage struct {
	Name           string  `json:"name"`
	Path           string  `json:"path"`
	UsedFormatted  string  `json:"used_formatted"`
	TotalFormatted string  `json:"total_formatted"`
	Percent        float64 `json:"percent"`
	Available      bool    `json:"available"`
}

// ExtraDisk is a configured mount to sample. Path must be absolute.
type ExtraDisk struct {
	Name string
	Path string
}

// ContainerCounter is an interface to get the running container count,
// allowing decoupling from the Docker package.
type ContainerCounter interface {
	ContainerCount() int
	IsAvailable() bool
}

// Collector periodically gathers system metrics.
type Collector struct {
	containerCounter   ContainerCounter
	temperatureEnabled atomic.Bool
	stop               chan struct{}
	extraDisks         []ExtraDisk
	diskPath           string
	diskLabel          string
	metrics            SystemMetrics
	diskGen            uint64
	interval           time.Duration
	mu                 sync.RWMutex
	stopOnce           sync.Once
}

// NewCollector creates a metrics collector with the given refresh interval.
func NewCollector(intervalSec int, cc ContainerCounter) *Collector {
	return &Collector{
		interval:         time.Duration(intervalSec) * time.Second,
		containerCounter: cc,
		stop:             make(chan struct{}),
		diskPath:         diskPath(),
		diskLabel:        "Disk",
		metrics:          SystemMetrics{DiskLabel: "Disk"},
	}
}

// SetDisks updates the root disk label and the extra mounts sampled on the
// next collection. A disks entry whose path is the root disk path is skipped
// so the bar never shows two root meters. Safe to call after a config reload.
func (c *Collector) SetDisks(label string, disks []ExtraDisk) {
	label = strings.TrimSpace(label)
	if label == "" {
		label = "Disk"
	}
	copied := make([]ExtraDisk, 0, len(disks))
	for _, d := range disks {
		if d.Path == "" || d.Path == c.diskPath {
			continue
		}
		copied = append(copied, d)
	}
	c.mu.Lock()
	c.diskLabel = label
	c.extraDisks = copied
	c.diskGen++
	gen := c.diskGen
	c.mu.Unlock()

	sampled := c.sampleDisks()
	c.mu.Lock()
	if c.diskGen == gen {
		applyDiskSample(&c.metrics, sampled)
	}
	c.mu.Unlock()
}

// diskPath returns the filesystem shown in the disk widget.
// Priority: HOMELAND_DISK_PATH env var → "/".
func diskPath() string {
	if p := os.Getenv("HOMELAND_DISK_PATH"); p != "" {
		return p
	}
	return "/"
}

// SetCPUTemperature enables CPU thermal sampling when requested.
func (c *Collector) SetCPUTemperature(enabled bool) { c.temperatureEnabled.Store(enabled) }

// Start begins periodic metrics collection in a background goroutine.
func (c *Collector) Start() {
	// Collect immediately
	c.collect()

	go func() {
		ticker := time.NewTicker(c.interval)
		defer ticker.Stop()
		for {
			select {
			case <-c.stop:
				return
			case <-ticker.C:
				c.collect()
			}
		}
	}()
	log.Println("[metrics] started metrics collection")
}

// Stop cancels the metrics collection goroutine. Safe to call more than once.
func (c *Collector) Stop() {
	c.stopOnce.Do(func() { close(c.stop) })
}

// Get returns the latest metrics snapshot.
func (c *Collector) Get() SystemMetrics {
	c.mu.RLock()
	defer c.mu.RUnlock()
	m := c.metrics
	if len(c.metrics.ExtraDisks) > 0 {
		m.ExtraDisks = append([]DiskUsage(nil), c.metrics.ExtraDisks...)
	}
	return m
}

// collect gathers all system metrics.
func (c *Collector) collect() {
	m := SystemMetrics{
		CollectedAt: time.Now(),
		NumCPUs:     runtime.NumCPU(),
	}

	// CPU usage (average over 1 second)
	if cpuPercent, err := cpu.Percent(time.Second, false); err == nil && len(cpuPercent) > 0 {
		m.CPUPercent = cpuPercent[0]
	} else if err != nil {
		log.Printf("[metrics] CPU collection error: %v", err)
	}

	// CPU-only thermal sensors; unavailable hardware does not report zero.
	if c.temperatureEnabled.Load() {
		if temps, err := host.SensorsTemperatures(); err == nil || len(temps) > 0 {
			m.CPUTemperature, m.CPUTemperatureAvailable = cpuTemperature(temps)
		}
	}
	// Memory usage
	if vmStat, err := mem.VirtualMemory(); err == nil {
		m.MemoryPercent = vmStat.UsedPercent
		m.MemoryUsedGB = float64(vmStat.Used) / (1024 * 1024 * 1024)
		m.MemoryTotalGB = float64(vmStat.Total) / (1024 * 1024 * 1024)
	} else {
		log.Printf("[metrics] memory collection error: %v", err)
	}

	sampled := c.sampleDisks()
	applyDiskSample(&m, sampled)

	// Host uptime — reads from HOST_PROC/proc/uptime if HOST_PROC is set
	if uptime, err := host.Uptime(); err == nil {
		m.UptimeSeconds = uptime
		m.UptimeFormatted = formatUptime(uptime)
		m.UptimeAvailable = true
	} else {
		log.Printf("[metrics] uptime collection error: %v", err)
		m.UptimeFormatted = "N/A"
		m.UptimeAvailable = false
	}

	// Container count — only report as available if Docker is actually reachable.
	if c.containerCounter != nil && c.containerCounter.IsAvailable() {
		count := c.containerCounter.ContainerCount()
		m.ContainerCount = count
		m.ContainerAvailable = true
	} else {
		m.ContainerAvailable = false
	}

	// A reload during collection may have refreshed disks already.
	// Resample if the disk set changed so this snapshot does not roll it back.
	for {
		c.mu.Lock()
		if c.diskGen == sampled.gen {
			applyDiskSample(&m, sampled)
			c.metrics = m
			c.mu.Unlock()
			return
		}
		c.mu.Unlock()
		sampled = c.sampleDisks()
	}
}

// diskSample is one reading of the root disk and the extra mounts.
type diskSample struct {
	label     string
	extra     []DiskUsage
	gen       uint64
	percent   float64
	usedGB    float64
	totalGB   float64
	available bool
}

// sampleDisks reads the current disk settings and measures them.
// It does not hold c.mu while calling the filesystem.
func (c *Collector) sampleDisks() diskSample {
	c.mu.RLock()
	s := diskSample{
		gen:   c.diskGen,
		label: c.diskLabel,
		extra: nil,
	}
	extras := append([]ExtraDisk(nil), c.extraDisks...)
	root := c.diskPath
	c.mu.RUnlock()
	if s.label == "" {
		s.label = "Disk"
	}

	if usage, err := disk.Usage(root); err == nil {
		s.percent = usage.UsedPercent
		s.usedGB = float64(usage.Used) / (1024 * 1024 * 1024)
		s.totalGB = float64(usage.Total) / (1024 * 1024 * 1024)
		s.available = true
	} else {
		log.Printf("[metrics] disk collection error for %s: %v", root, err)
	}

	mounts, mountErr := readMountPoints()
	s.extra = make([]DiskUsage, 0, len(extras))
	for _, d := range extras {
		s.extra = append(s.extra, sampleExtraDisk(d, mounts, mountErr))
	}
	return s
}

func applyDiskSample(m *SystemMetrics, s diskSample) {
	m.DiskLabel = s.label
	m.DiskPercent = s.percent
	m.DiskUsedGB = s.usedGB
	m.DiskTotalGB = s.totalGB
	m.DiskAvailable = s.available
	m.ExtraDisks = s.extra
}

// sampleExtraDisk reads one configured mount. Missing, unreadable, or
// unmounted paths stay in the list as unavailable instead of failing the bar.
func sampleExtraDisk(d ExtraDisk, mounts map[string]struct{}, mountErr error) DiskUsage {
	u := DiskUsage{Name: d.Name, Path: d.Path}
	if d.Name == "" {
		u.Name = filepath.Base(d.Path)
	}
	if mountErr != nil {
		log.Printf("[metrics] disk %s: cannot read mounts: %v", d.Path, mountErr)
		return u
	}
	if _, ok := mounts[d.Path]; !ok {
		log.Printf("[metrics] disk %s: path is missing or not a mount", d.Path)
		return u
	}
	usage, err := disk.Usage(d.Path)
	if err != nil {
		log.Printf("[metrics] disk collection error for %s: %v", d.Path, err)
		return u
	}
	u.Percent = usage.UsedPercent
	u.UsedFormatted = formatBytes(usage.Used)
	u.TotalFormatted = formatBytes(usage.Total)
	u.Available = true
	return u
}

// readMountPoints returns the mount targets from this process's mount table.
func readMountPoints() (map[string]struct{}, error) {
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil, err
	}
	return parseMountPoints(data), nil
}

// parseMountPoints extracts mount targets from mountinfo text.
// The mount point is the fifth field; spaces and a few other bytes are octal-escaped.
func parseMountPoints(data []byte) map[string]struct{} {
	out := make(map[string]struct{})
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		out[filepath.Clean(unescapeMount(fields[4]))] = struct{}{}
	}
	return out
}

func unescapeMount(s string) string {
	replacer := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	return replacer.Replace(s)
}

// formatBytes renders a size with a unit that stays readable from megabytes
// through petabytes.
func formatBytes(n uint64) string {
	const (
		kb = 1024
		mb = 1024 * kb
		gb = 1024 * mb
		tb = 1024 * gb
		pb = 1024 * tb
	)
	switch {
	case n >= pb:
		return fmt.Sprintf("%.1f PB", float64(n)/float64(pb))
	case n >= tb:
		return fmt.Sprintf("%.1f TB", float64(n)/float64(tb))
	case n >= gb:
		v := float64(n) / float64(gb)
		if v >= 10 {
			return fmt.Sprintf("%.0f GB", v)
		}
		return fmt.Sprintf("%.1f GB", v)
	case n >= mb:
		return fmt.Sprintf("%.0f MB", float64(n)/float64(mb))
	default:
		return fmt.Sprintf("%d KB", n/kb)
	}
}

// formatUptime converts seconds to a human-readable format like "3d 14h 22m".
func formatUptime(seconds uint64) string {
	days := seconds / 86400
	hours := (seconds % 86400) / 3600
	minutes := (seconds % 3600) / 60

	if days > 0 {
		return fmt.Sprintf("%dd %dh %dm", days, hours, minutes)
	}
	if hours > 0 {
		return fmt.Sprintf("%dh %dm", hours, minutes)
	}
	return fmt.Sprintf("%dm", minutes)
}

// cpuTemperature selects the hottest identifiable CPU reading, avoiding GPU,
// NVMe and motherboard temperatures exposed via the same sensors API.
func cpuTemperature(temps []host.TemperatureStat) (float64, bool) {
	var max float64
	var found bool
	for _, t := range temps {
		key := strings.ToLower(t.SensorKey)
		if !(strings.Contains(key, "coretemp") || strings.Contains(key, "k10temp") || strings.Contains(key, "cpu") || strings.Contains(key, "package") || strings.Contains(key, "tctl") || strings.Contains(key, "tdie")) {
			continue
		}
		if t.Temperature <= 0 || t.Temperature > 150 || math.IsNaN(t.Temperature) {
			continue
		}
		if !found || t.Temperature > max {
			max, found = t.Temperature, true
		}
	}
	return max, found
}
