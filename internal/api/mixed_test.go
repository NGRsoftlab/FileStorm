package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"file-generator/internal/config"
	"file-generator/internal/models"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMixedStreamHTTP(t *testing.T) {
	t.Chdir("../..")
	originals := map[[32]byte]bool{}
	paths, err := filepath.Glob("configs/malicious/usual-suspects-master/doc/malicious/*.doc")
	if err != nil || len(paths) == 0 {
		t.Fatal("missing DOC fixtures")
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		originals[sha256.Sum256(data)] = true
	}
	for _, tc := range []struct {
		name, load, size string
		percent, count   int
	}{
		{"fixed-uniform", "uniform", "fixed", 30, 10},
		{"range-bursty", "bursty", "range", 40, 10},
		{"only-synthetic", "bursty", "fixed", 0, 3},
		{"only-samples", "uniform", "fixed", 100, 3},
		{"round-half-up", "uniform", "fixed", 50, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{}
			cfg.Generator.OutputPath = t.TempDir()
			cfg.Generator.MinSizeMB, cfg.Generator.MaxSizeMB = 0.001, 100
			h := NewHandler(config.NewConfigService(cfg))
			server := httptest.NewServer(http.HandlerFunc(h.BatchGenerateHandler))
			defer server.Close()
			req := models.BatchGenerateRequest{Mode: models.ModeMixed, LoadMode: tc.load, SizeMode: tc.size,
				SamplePercent: tc.percent, Count: tc.count, RatePerMinute: 60000, SizeMB: 0.002,
				MinSizeMB: 0.002, MaxSizeMB: 0.003}
			if tc.percent < 100 {
				req.FileTypes = []string{"binary"}
			}
			if tc.percent > 0 {
				req.MaliciousTypes = []string{"doc"}
			}
			data, _ := json.Marshal(req)
			response, err := http.Post(server.URL, "application/json", bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(response.Body)
			response.Body.Close()
			if response.StatusCode != 200 {
				t.Fatalf("HTTP %d: %s", response.StatusCode, body)
			}
			var result models.BatchGenerateResponse
			if err := json.Unmarshal(body, &result); err != nil {
				t.Fatal(err)
			}
			var task *models.GenerationTask
			deadline := time.Now().Add(10 * time.Second)
			for {
				task, err = h.generator.GetTaskStatus(result.TaskID)
				if err != nil {
					t.Fatal(err)
				}
				if task.Status != "running" {
					break
				}
				if time.Now().After(deadline) {
					h.generator.CancelGeneration(result.TaskID)
					t.Fatal("timed out")
				}
				time.Sleep(10 * time.Millisecond)
			}
			expected := int(math.Round(float64(tc.count*tc.percent) / 100))
			if task.Status != "completed" || task.GeneratedSamples != expected || task.GeneratedSynthetic != tc.count-expected || task.Failed != 0 {
				t.Fatalf("wrong completed mix: %+v", task)
			}
			entries, _ := os.ReadDir(cfg.Generator.OutputPath)
			if len(entries) != tc.count {
				t.Fatalf("got %d files", len(entries))
			}
			sampleCount := 0
			counters := map[string]bool{}
			for _, entry := range entries {
				name := entry.Name()
				stem := strings.TrimSuffix(name, filepath.Ext(name))
				counter := stem[strings.LastIndex(stem, "_")+1:]
				if counters[counter] {
					t.Fatalf("duplicate counter %s", counter)
				}
				counters[counter] = true
				data, err := os.ReadFile(filepath.Join(cfg.Generator.OutputPath, name))
				if err != nil {
					t.Fatal(err)
				}
				if strings.HasPrefix(name, "malicious_") {
					sampleCount++
					if !originals[sha256.Sum256(data)] {
						t.Fatal("sample content was changed")
					}
				} else {
					min, max := 2097, 2097
					if tc.size == "range" {
						max = 3146
					}
					if len(data) < min || len(data) > max {
						t.Fatalf("incorrect synthetic size %d", len(data))
					}
				}
			}
			if sampleCount != expected {
				t.Fatalf("file mix mismatch: %d", sampleCount)
			}
			for i := 1; i <= tc.count; i++ {
				if !counters[fmt.Sprintf("%06d", i)] {
					t.Fatal("missing counter", i)
				}
			}
		})
	}
}

func TestMixedRejectsInvalidRequests(t *testing.T) {
	t.Chdir("../..")
	cfg := &config.Config{}
	cfg.Generator.OutputPath = t.TempDir()
	cfg.Generator.MinSizeMB, cfg.Generator.MaxSizeMB = 0.001, 100
	h := NewHandler(config.NewConfigService(cfg))
	for _, change := range []func(*models.BatchGenerateRequest){
		func(r *models.BatchGenerateRequest) { r.SamplePercent = -1 },
		func(r *models.BatchGenerateRequest) { r.SamplePercent = 101 },
		func(r *models.BatchGenerateRequest) { r.MaliciousTypes = nil },
		func(r *models.BatchGenerateRequest) { r.FileTypes = nil },
		func(r *models.BatchGenerateRequest) { r.LoadMode = "wrong" },
		func(r *models.BatchGenerateRequest) { r.SizeMode = "wrong" },
		func(r *models.BatchGenerateRequest) { r.SizeMode = "range"; r.MinSizeMB = 1; r.MaxSizeMB = 0.5 },
		func(r *models.BatchGenerateRequest) { r.RatePerMinute = 0 },
	} {
		req := models.BatchGenerateRequest{Mode: models.ModeMixed, SamplePercent: 50, Count: 2, RatePerMinute: 60, SizeMB: 0.002, FileTypes: []string{"binary"}, MaliciousTypes: []string{"doc"}}
		change(&req)
		body, _ := json.Marshal(req)
		response := httptest.NewRecorder()
		h.BatchGenerateHandler(response, httptest.NewRequest("POST", "/", bytes.NewReader(body)))
		if response.Code != 400 {
			t.Fatalf("accepted invalid request %s: %d", body, response.Code)
		}
	}
}
