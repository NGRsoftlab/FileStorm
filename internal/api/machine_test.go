package api

import (
	"context"
	"encoding/json"
	"file-generator/internal/config"
	"file-generator/internal/monitor"
	"net/http/httptest"
	"testing"
	"time"
)

func TestMachineEndpointAndServerHistory(t *testing.T) {
	cfg := &config.Config{}
	cfg.Generator.OutputPath = t.TempDir()
	h := NewHandler(config.NewConfigService(cfg))
	read := func() monitor.History {
		t.Helper()
		w := httptest.NewRecorder()
		h.MachineMetricsHandler(w, httptest.NewRequest("GET", "/api/v1/monitoring/machine", nil))
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("invalid response")
		}
		var history monitor.History
		if err := json.Unmarshal(w.Body.Bytes(), &history); err != nil {
			t.Fatal(err)
		}
		if history.Samples == nil || history.IntervalSeconds != 5 || history.Scope == "" {
			t.Fatal("invalid schema")
		}
		return history
	}
	if len(read().Samples) != 0 {
		t.Fatal("initial history must be empty")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.StartMonitoring(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for len(read().Samples) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("collector did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	first, second := read(), read()
	if !first.Samples[0].Time.Equal(second.Samples[0].Time) {
		t.Fatal("request reset history")
	}
}
