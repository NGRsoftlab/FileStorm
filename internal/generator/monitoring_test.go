package generator

import (
	"file-generator/internal/models"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFailedTaskReportsErrorAndFinishTime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(path, []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	g := NewGenerator(path)
	id, err := g.GenerateBatchFiles(models.BatchGenerateRequest{Count: 1, RatePerMinute: 60000, SizeMB: 0.001, FileType: "binary"})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		task, _ := g.GetTaskStatus(id)
		if task.Status == "failed" {
			if task.Failed != 1 || task.Generated != 0 || task.LastError == "" || task.FinishedAt == nil {
				t.Fatalf("missing failure details: %+v", task)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("failure timeout")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestTaskSnapshotsAreIndependent(t *testing.T) {
	g := NewGenerator(t.TempDir())
	g.tasks["one"] = &models.GenerationTask{ID: "one", StartTime: time.Now(), FileTypes: []string{"binary"}, FormatCounts: map[string]int{"binary": 1}}
	list := g.ListTasks()
	list[0].FileTypes[0] = "pdf"
	list[0].FormatCounts["binary"] = 100
	status, _ := g.GetTaskStatus("one")
	if status.FileTypes[0] != "binary" || status.FormatCounts["binary"] != 1 {
		t.Fatal("snapshot mutated original")
	}
	status.FormatCounts["binary"] = 200
	if g.ListTasks()[0].FormatCounts["binary"] != 1 {
		t.Fatal("status mutated original")
	}
}

func TestTaskCancellationMetrics(t *testing.T) {
	g := NewGenerator(t.TempDir())
	id, err := g.GenerateBatchFiles(models.BatchGenerateRequest{Count: 10, RatePerMinute: 1, SizeMB: 0.001, FileType: "binary"})
	if err != nil {
		t.Fatal(err)
	}
	if err := g.CancelGeneration(id); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		task, _ := g.GetTaskStatus(id)
		if task.Status == "cancelled" {
			if task.FinishedAt == nil || task.Generated != 0 {
				t.Fatal("invalid cancellation metrics")
			}
			break
		}
		if task.Status != "cancelling" {
			t.Fatal("expected stopping status")
		}
		if time.Now().After(deadline) {
			t.Fatal("cancel timeout")
		}
		time.Sleep(time.Millisecond)
	}
}
