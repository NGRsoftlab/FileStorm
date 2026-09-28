package monitor

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/process"
)

const Interval = 5 * time.Second
const capacity = 721

type Sample struct {
	Time            time.Time         `json:"time"`
	CPU             *float64          `json:"cpu"`
	MemoryUsed      *float64          `json:"memory_used"`
	MemoryAvailable *float64          `json:"memory_available"`
	ProcessMemory   *float64          `json:"process_memory"`
	ReadMB          *float64          `json:"read_mb"`
	WriteMB         *float64          `json:"write_mb"`
	ReadMS          *float64          `json:"read_ms"`
	WriteMS         *float64          `json:"write_ms"`
	Queue           *float64          `json:"queue"`
	FreeGB          *float64          `json:"free_gb"`
	FreePercent     *float64          `json:"free_percent"`
	FilesPerMinute  *float64          `json:"files_per_minute"`
	GeneratedMB     *float64          `json:"generated_mb"`
	Target          float64           `json:"target"`
	OutputPath      string            `json:"output_path"`
	Device          string            `json:"device"`
	Issues          map[string]string `json:"issues"`
}

type History struct {
	Samples         []Sample `json:"samples"`
	IntervalSeconds int      `json:"interval_seconds"`
	Scope           string   `json:"scope"`
}

type Collector struct {
	mu                           sync.RWMutex
	history                      []Sample
	next                         int
	path                         func() string
	counters                     func() (uint64, uint64, float64)
	previousTime                 time.Time
	previousCPU                  *cpu.TimesStat
	previousDisk                 *disk.IOCountersStat
	previousDevice               string
	previousPath                 string
	previousFiles, previousBytes uint64
	process                      *process.Process
	start                        sync.Once
}

func New(path func() string, counters func() (uint64, uint64, float64)) *Collector {
	p, _ := process.NewProcess(int32(os.Getpid()))
	return &Collector{path: path, counters: counters, process: p}
}

// Start has one owner and stops with the server's context, not a browser tab.
func (c *Collector) Start(ctx context.Context) {
	c.start.Do(func() {
		go func() {
			c.collect(ctx)
			ticker := time.NewTicker(Interval)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					c.collect(ctx)
				}
			}
		}()
	})
}

func (c *Collector) History() History {
	c.mu.RLock()
	defer c.mu.RUnlock()
	items := make([]Sample, 0, len(c.history))
	items = append(items, c.history[c.next:]...)
	items = append(items, c.history[:c.next]...)
	return History{items, int(Interval.Seconds()), "CPU и RAM: система, видимая процессу (не лимиты Docker). Диск: устройство папки вывода. Память генератора: RSS."}
}

func (c *Collector) append(s Sample) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.history) < capacity {
		c.history = append(c.history, s)
		return
	}
	c.history[c.next] = s
	c.next = (c.next + 1) % capacity
}

func number(v float64) *float64 { return &v }

func delta(current, previous uint64, seconds float64) *float64 {
	if seconds <= 0 || current < previous {
		return nil
	}
	return number(float64(current-previous) / seconds)
}

func latency(currentTime, previousTime, currentCount, previousCount uint64) *float64 {
	if currentTime < previousTime || currentCount <= previousCount {
		return nil
	}
	return number(float64(currentTime-previousTime) / float64(currentCount-previousCount))
}

func cpuPercent(a, b cpu.TimesStat) *float64 {
	// Guest time is already part of user/nice on Linux.
	total := func(s cpu.TimesStat) float64 {
		return s.User + s.System + s.Nice + s.Idle + s.Iowait + s.Irq + s.Softirq + s.Steal
	}
	d := total(b) - total(a)
	idle := b.Idle + b.Iowait - a.Idle - a.Iowait
	if d <= 0 || idle < 0 || idle > d {
		return nil
	}
	return number(100 * (d - idle) / d)
}

func deviceFor(path string, partitions []disk.PartitionStat) string {
	best, device := -1, ""
	for _, p := range partitions {
		mount := filepath.Clean(p.Mountpoint)
		if path != mount && !strings.HasPrefix(path, strings.TrimSuffix(mount, string(os.PathSeparator))+string(os.PathSeparator)) {
			continue
		}
		if len(mount) > best {
			best, device = len(mount), p.Device
		}
	}
	return device
}

func (c *Collector) collect(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, 4*time.Second)
	defer cancel()
	now := time.Now()
	seconds := now.Sub(c.previousTime).Seconds()
	s := Sample{Time: now, OutputPath: c.path(), Issues: make(map[string]string)}
	if times, err := cpu.TimesWithContext(ctx, false); err == nil && len(times) > 0 {
		if c.previousCPU != nil {
			s.CPU = cpuPercent(*c.previousCPU, times[0])
		}
		c.previousCPU = &times[0]
	} else {
		c.previousCPU = nil
		s.Issues["cpu"] = "Системная статистика CPU недоступна"
	}
	if m, err := mem.VirtualMemoryWithContext(ctx); err == nil {
		s.MemoryUsed = number(float64(m.Total-m.Available) / (1 << 30))
		s.MemoryAvailable = number(float64(m.Available) / (1 << 30))
	} else {
		s.Issues["memory"] = "Системная статистика памяти недоступна"
	}
	if c.process != nil {
		if m, err := c.process.MemoryInfoWithContext(ctx); err == nil {
			s.ProcessMemory = number(float64(m.RSS) / (1 << 30))
		}
	}
	if s.ProcessMemory == nil {
		s.Issues["process"] = "RSS процесса недоступна"
	}
	if usage, err := disk.UsageWithContext(ctx, s.OutputPath); err == nil && usage.Total > 0 {
		s.FreeGB = number(float64(usage.Free) / (1 << 30))
		s.FreePercent = number(float64(usage.Free) * 100 / float64(usage.Total))
	} else {
		s.Issues["space"] = "Файловая система папки вывода недоступна"
	}
	resolved, err := filepath.EvalSymlinks(s.OutputPath)
	if err != nil {
		resolved = s.OutputPath
	}
	partitions, _ := disk.PartitionsWithContext(ctx, true)
	s.Device = deviceFor(resolved, partitions)
	device := s.Device
	if real, err := filepath.EvalSymlinks(device); err == nil {
		device = real
	}
	if backing := backingDevice(s.OutputPath); backing != "" {
		device = backing
		s.Device = backing
	}
	stats, ioErr := disk.IOCountersWithContext(ctx, filepath.Base(device))
	stat, ok := stats[filepath.Base(device)]
	if ioErr == nil && ok && device != "" {
		if c.previousDisk != nil && c.previousDevice == device && c.previousPath == s.OutputPath {
			previous := c.previousDisk
			s.ReadMB = delta(stat.ReadBytes, previous.ReadBytes, seconds*(1<<20))
			s.WriteMB = delta(stat.WriteBytes, previous.WriteBytes, seconds*(1<<20))
			if runtime.GOOS == "linux" {
				s.ReadMS = latency(stat.ReadTime, previous.ReadTime, stat.ReadCount, previous.ReadCount)
				s.WriteMS = latency(stat.WriteTime, previous.WriteTime, stat.WriteCount, previous.WriteCount)
				s.Queue = delta(stat.WeightedIO, previous.WeightedIO, seconds*1000)
			}
		}
		c.previousDisk = &stat
	} else {
		c.previousDisk = nil
		s.Issues["disk"] = "Нет доступа к счётчикам устройства папки вывода (например, Docker overlay или APFS)"
	}
	if runtime.GOOS != "linux" {
		s.Issues["latency"] = "Задержка и очередь доступны для блочных устройств Linux"
	}
	c.previousDevice = device
	c.previousPath = s.OutputPath
	files, bytes, target := c.counters()
	s.Target = target
	if !c.previousTime.IsZero() {
		s.FilesPerMinute = delta(files, c.previousFiles, seconds/60)
		s.GeneratedMB = delta(bytes, c.previousBytes, seconds*(1<<20))
	}
	c.previousFiles, c.previousBytes = files, bytes
	c.previousTime = now
	c.append(s)
}
