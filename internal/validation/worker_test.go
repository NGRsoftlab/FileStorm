package validation

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkerClientContract(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer worker-secret" {
			t.Error("missing worker auth")
		}
		if r.URL.Path == "/health" {
			w.WriteHeader(200)
			return
		}
		q := r.URL.Query()
		if q.Get("format") == "pdf" {
			if q.Get("pdf_mode") != "strict" || q.Has("office_version") {
				t.Error("invalid PDF query", q)
			}
		} else {
			if q.Get("office_version") != "Office2021" || q.Has("pdf_mode") {
				t.Error("invalid OOXML query", q)
			}
		}
		body, _ := io.ReadAll(r.Body)
		if string(body) != "fixture" {
			t.Error("wrong raw upload")
		}
		json.NewEncoder(w).Encode(Check{Status: "valid", Validator: "test", Version: "1"})
	}))
	defer server.Close()
	w := NewWorker(server.URL, "worker-secret")
	if err := w.Health(context.Background()); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "fixture")
	if err := os.WriteFile(p, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"pdf", "docx"} {
		profile := "Office2021"
		if format == "pdf" {
			profile = "strict"
		}
		r := w.Check(context.Background(), p, format, profile, testConfig())
		if r.Status != "valid" || r.Profile != profile {
			t.Fatal(r)
		}
	}
}

func TestWorkerLongDiagnosticKeepsInvalidStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(Check{Status: "invalid", Details: strings.Repeat("schema error\n", 20000)})
	}))
	defer server.Close()
	p := filepath.Join(t.TempDir(), "fixture")
	if err := os.WriteFile(p, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	result := NewWorker(server.URL, "test").Check(context.Background(), p, "docx", "Office2021", testConfig())
	if result.Status != "invalid" || len(result.Details) != 32768 {
		t.Fatalf("large diagnostic incorrectly classified: %s, %d bytes", result.Status, len(result.Details))
	}
}
