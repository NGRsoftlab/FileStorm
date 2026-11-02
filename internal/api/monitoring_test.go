package api

import (
	"encoding/json"
	"file-generator/internal/config"
	"file-generator/internal/models"
	"net/http/httptest"
	"testing"
	"time"
)

func TestTaskListRestoresServerState(t *testing.T) {
	cfg := &config.Config{}
	cfg.Generator.OutputPath = t.TempDir()
	h := NewHandler(config.NewConfigService(cfg))
	read := func() []models.GenerationTask {
		t.Helper()
		response := httptest.NewRecorder()
		h.ListTasksHandler(response, httptest.NewRequest("GET", "/api/v1/tasks", nil))
		if response.Code != 200 || response.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("invalid list response")
		}
		var tasks []models.GenerationTask
		if err := json.Unmarshal(response.Body.Bytes(), &tasks); err != nil {
			t.Fatal(err)
		}
		if tasks == nil {
			t.Fatal("expected an array, not null")
		}
		return tasks
	}
	if len(read()) != 0 {
		t.Fatal("expected empty initial list")
	}
	id, err := h.generator.GenerateBatchFiles(models.BatchGenerateRequest{Count: 5, RatePerMinute: 600, SizeMB: 0.001, FileType: "binary"})
	if err != nil {
		t.Fatal(err)
	}
	defer h.generator.CancelGeneration(id)
	first := read()
	if len(first) != 1 || first[0].ID != id || first[0].RatePerMinute != 600 {
		t.Fatalf("task not restored: %+v", first)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		tasks := read()
		if tasks[0].Status == "completed" {
			if tasks[0].Generated != 5 || tasks[0].Scheduled != 5 || tasks[0].FormatCounts["binary"] != 5 || tasks[0].FinishedAt == nil {
				t.Fatalf("invalid metrics: %+v", tasks[0])
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("task timeout")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(read()) != 1 {
		t.Fatal("completed task missing after a new request")
	}
}

func TestBuildInfoEndpoint(t *testing.T) {
	response := httptest.NewRecorder()
	(&Handler{}).BuildInfoHandler(response, httptest.NewRequest("GET", "/api/v1/version", nil))
	var info map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if response.Code != 200 || info["version"] == "" || info["commit"] == "" || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("missing build info", info)
	}
}
