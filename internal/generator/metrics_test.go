package generator

import (
	"file-generator/internal/models"
	"os"
	"path/filepath"
	"testing"
)

func TestActualOutputCountersAllFormats(t *testing.T) {
	g := NewGenerator(t.TempDir())
	var total uint64
	for i, format := range []string{"binary", "text", "json", "pdf", "exe", "zip", "zip_password"} {
		name := "sample." + format
		if err := g.generateByType(name, format, 0.001, 2, "123"); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(g.getOutputPath(), name)
		stat, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		total += uint64(stat.Size())
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		files, bytes, _ := g.Metrics()
		if files != uint64(i+1) || bytes != total {
			t.Fatalf("%s: %d/%d bytes, %d files", format, bytes, total, files)
		}
	}
	source := filepath.Join(t.TempDir(), "fixture.txt")
	if err := os.WriteFile(source, []byte("test fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := g.copyMaliciousSample(source, "copy.txt"); err != nil {
		t.Fatal(err)
	}
	files, bytes, _ := g.Metrics()
	if files != 8 || bytes != total+12 {
		t.Fatal("sample copy not counted")
	}
	if err := g.GenerateFile("missing/file.bin", 0.001); err == nil {
		t.Fatal("expected failure")
	}
	newFiles, newBytes, _ := g.Metrics()
	if newFiles != files || newBytes != bytes {
		t.Fatal("failed file was counted")
	}
}

func TestTargetIncludesOnlyRunningTasks(t *testing.T) {
	g := NewGenerator(t.TempDir())
	g.tasks["a"] = &models.GenerationTask{Status: "running", RatePerMinute: 30}
	g.tasks["b"] = &models.GenerationTask{Status: "running", RatePerMinute: 60}
	g.tasks["c"] = &models.GenerationTask{Status: "cancelling", RatePerMinute: 60}
	_, _, target := g.Metrics()
	if target != 90 {
		t.Fatal(target)
	}
}
