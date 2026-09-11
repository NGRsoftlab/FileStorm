package api

import (
	"bytes"
	"encoding/json"
	"file-generator/internal/config"
	"file-generator/internal/models"
	"file-generator/web"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMaliciousHTTPGeneration(t *testing.T) {
	t.Chdir("../..")
	cfg := &config.Config{}
	cfg.Generator.OutputPath = t.TempDir()
	cfg.Generator.MinSizeMB = 0.001
	cfg.Generator.MaxSizeMB = 100
	h := NewHandler(config.NewConfigService(cfg))
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/batch-generate", h.BatchGenerateHandler)
	mux.Handle("/", web.Handler())
	server := httptest.NewServer(mux)
	defer server.Close()
	send := func(payload string, status int) models.BatchGenerateResponse {
		t.Helper()
		resp, err := http.Post(server.URL+"/api/v1/batch-generate", "application/json", strings.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var body bytes.Buffer
		body.ReadFrom(resp.Body)
		if resp.StatusCode != status {
			t.Fatalf("%s: HTTP %d: %s", payload, resp.StatusCode, body.String())
		}
		var result models.BatchGenerateResponse
		if status == 200 {
			if err := json.Unmarshal(body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
		}
		return result
	}
	cases := make(map[string]string)
	for format := range models.SupportedMaliciousTypes {
		cases[format] = `"malicious_types":["` + format + `"]`
	}
	cases["multiple"] = `"malicious_types":["pdf","doc","zip"]`
	cases["normalized"] = `"malicious_types":[" PDF ",".DOC","pdf"]`
	cases["legacy"] = `"file_types":["doc","pdf"]`
	cases["priority"] = `"malicious_types":["doc"],"file_type":"binary"`
	for name, fields := range cases {
		t.Run(name, func(t *testing.T) {
			result := send(`{"mode":"malicious","count":1,"rate_per_minute":60000,`+fields+`}`, 200)
			deadline := time.Now().Add(5 * time.Second)
			for {
				task, err := h.generator.GetTaskStatus(result.TaskID)
				if err != nil {
					t.Fatal(err)
				}
				if task.Status != "running" {
					if task.Generated != 1 {
						t.Fatalf("generation failed: %+v", task)
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("generation timed out")
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
	send(`{"mode":"malicious","rate_per_minute":1,"count":1,"file_type":"binary"}`, 400)
	send(`{"mode":"malicious","rate_per_minute":1,"count":1,"malicious_types":[],"file_type":"pdf"}`, 400)
	send(`{"mode":"malicious","rate_per_minute":1,"count":1,"malicious_types":["exe"]}`, 400)
	files, err := os.ReadDir(cfg.Generator.OutputPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != len(cases) {
		t.Fatalf("got %d files for %d tasks", len(files), len(cases))
	}
	for _, file := range files {
		if !strings.Contains(file.Name(), "_000001.") {
			t.Fatalf("bad counter: %s", file.Name())
		}
		data, err := os.ReadFile(filepath.Join(cfg.Generator.OutputPath, file.Name()))
		if err != nil || len(data) == 0 {
			t.Fatalf("empty/unreadable output: %s", file.Name())
		}
	}
}
