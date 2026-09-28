package monitor

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
)

func TestRatesAndReset(t *testing.T) {
	if got := delta(1024, 512, 2); got == nil || *got != 256 {
		t.Fatal(got)
	}
	if delta(1, 2, 5) != nil || delta(2, 1, 0) != nil {
		t.Fatal("counter reset must be unavailable")
	}
	if latency(10, 5, 1, 1) != nil {
		t.Fatal("no completed I/O is not zero latency")
	}
	if got := latency(30, 10, 5, 3); got == nil || *got != 10 {
		t.Fatal(got)
	}
	a := cpu.TimesStat{Idle: 20, User: 20}
	b := cpu.TimesStat{Idle: 30, User: 30, Guest: 10}
	if got := cpuPercent(a, b); got == nil || *got != 50 {
		t.Fatal(got)
	}
}

func TestHistoryBoundAndOrder(t *testing.T) {
	c := New(func() string { return "" }, func() (uint64, uint64, float64) { return 0, 0, 0 })
	for i := 0; i < capacity+10; i++ {
		c.append(Sample{Target: float64(i)})
	}
	h := c.History()
	if len(h.Samples) != capacity || h.Samples[0].Target != 10 || h.Samples[capacity-1].Target != capacity+9 {
		t.Fatal("invalid ring order")
	}
	h.Samples[0].Target = -1
	if c.History().Samples[0].Target != 10 {
		t.Fatal("history slice aliases collector")
	}
}

func TestOutputMountSelection(t *testing.T) {
	parts := []disk.PartitionStat{{Mountpoint: "/", Device: "overlay"}, {Mountpoint: "/data", Device: "/dev/sda1"}, {Mountpoint: "/data/nested", Device: "/dev/sdb1"}}
	for path, want := range map[string]string{"/data/file": "/dev/sda1", "/data/nested/output": "/dev/sdb1", "/database": "overlay"} {
		if got := deviceFor(path, parts); got != want {
			t.Fatalf("%s: %s", path, got)
		}
	}
}

func TestCollectAndPathChange(t *testing.T) {
	path := t.TempDir()
	var files, bytes uint64
	c := New(func() string { return path }, func() (uint64, uint64, float64) { return files, bytes, 30 })
	c.collect(context.Background())
	first := c.History().Samples[0]
	if first.FilesPerMinute != nil || first.CPU != nil || first.FreeGB == nil {
		t.Fatalf("bad initial sample: %+v", first)
	}
	files, bytes = 2, 2<<20
	c.previousTime = time.Now().Add(-5 * time.Second)
	c.collect(context.Background())
	s := c.History().Samples[1]
	if s.FilesPerMinute == nil || *s.FilesPerMinute < 23 || *s.FilesPerMinute > 25 || s.GeneratedMB == nil || s.Target != 30 {
		t.Fatalf("invalid rates: %+v", s)
	}
	path = filepath.Join(path, "missing")
	c.collect(context.Background())
	s = c.History().Samples[2]
	if s.FreeGB != nil || s.Issues["space"] == "" || s.OutputPath != path {
		t.Fatal("path switch must not reuse old space values")
	}
	if _, err := json.Marshal(c.History()); err != nil {
		t.Fatal(err)
	}
}
