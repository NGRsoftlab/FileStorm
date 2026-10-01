package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testConfig(t *testing.T) config {
	t.Helper()
	return config{token: strings.Repeat("test-secret-", 4), tempDir: t.TempDir(), maxBytes: 1024, concurrency: 2, maxOutput: 1 << 20, uploadTimeout: time.Second, validationTimeout: time.Second}
}
func request(w *worker, method, target, body, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	out := httptest.NewRecorder()
	w.ServeHTTP(out, r)
	return out
}
func decode(t *testing.T, r *httptest.ResponseRecorder) result {
	t.Helper()
	var out result
	if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil {
		t.Fatal(err, r.Body.String())
	}
	if out.Status == "" || out.Details == "" || out.Validator == "" || out.Version == "" {
		t.Fatalf("incomplete contract: %+v", out)
	}
	return out
}
func assertClean(t *testing.T, c config) {
	t.Helper()
	files, err := os.ReadDir(c.tempDir)
	if err != nil || len(files) != 0 {
		t.Fatalf("leaked uploads: %v %v", files, err)
	}
}

func TestHTTPContract(t *testing.T) {
	c := testConfig(t)
	w := newWorker(c, func(ctx context.Context, path string, s selection) result {
		data, err := os.ReadFile(path)
		if err != nil || string(data) != "pdf" {
			t.Errorf("raw body: %q %v", data, err)
		}
		if filepath.Ext(path) != ".pdf" {
			t.Error(path)
		}
		return s.response("valid", "validation ok")
	})
	for _, tc := range []struct {
		name, method, url, body, token, status string
		code                                   int
	}{
		{"missing auth", "POST", "/validate?format=pdf", "pdf", "", "error", 401},
		{"wrong auth", "POST", "/validate?format=pdf", "pdf", "wrong", "error", 401},
		{"method", "GET", "/validate?format=pdf", "", c.token, "error", 405},
		{"route", "POST", "/elsewhere", "pdf", c.token, "error", 404},
		{"format", "POST", "/validate?format=exe", "pdf", c.token, "unsupported", 400},
		{"duplicate", "POST", "/validate?format=pdf&format=docx", "pdf", c.token, "unsupported", 400},
		{"bad query", "POST", "/validate?format=%zz", "pdf", c.token, "unsupported", 400},
		{"bad mode", "POST", "/validate?format=pdf&pdf_mode=no", "pdf", c.token, "unsupported", 400},
		{"bad office", "POST", "/validate?format=docx&office_version=Office2024", "pdf", c.token, "unsupported", 400},
		{"cross options", "POST", "/validate?format=pdf&office_version=Office2021", "pdf", c.token, "unsupported", 400},
		{"timeout small", "POST", "/validate?format=pdf&timeout_seconds=4", "pdf", c.token, "unsupported", 400},
		{"timeout large", "POST", "/validate?format=pdf&timeout_seconds=301", "pdf", c.token, "unsupported", 400},
		{"timeout not int", "POST", "/validate?format=pdf&timeout_seconds=5.0", "pdf", c.token, "unsupported", 400},
		{"empty", "POST", "/validate?format=pdf", "", c.token, "invalid", 400},
		{"oversize", "POST", "/validate?format=pdf", strings.Repeat("a", 1025), c.token, "error", 413},
		{"valid", "POST", "/validate?format=pdf&timeout_seconds=5", "pdf", c.token, "valid", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := request(w, tc.method, tc.url, tc.body, tc.token)
			if out.Code != tc.code || decode(t, out).Status != tc.status {
				t.Fatalf("%d %s", out.Code, out.Body.String())
			}
			assertClean(t, c)
		})
	}
}

func TestChunkedLimitAndEncodings(t *testing.T) {
	c := testConfig(t)
	w := newWorker(c, func(context.Context, string, selection) result { t.Error("validator ran"); return result{} })
	for _, encoding := range []string{"", "gzip", "multipart/form-data; boundary=x"} {
		r := httptest.NewRequest("POST", "/validate?format=pdf", strings.NewReader(strings.Repeat("x", 1025)))
		r.ContentLength = -1
		r.Header.Set("Authorization", "Bearer "+c.token)
		want := 413
		if encoding == "gzip" {
			r.Header.Set("Content-Encoding", encoding)
			want = 415
		} else if encoding != "" {
			r.Header.Set("Content-Type", encoding)
			want = 415
		}
		out := httptest.NewRecorder()
		w.ServeHTTP(out, r)
		if out.Code != want {
			t.Fatal(out.Code, out.Body.String())
		}
		assertClean(t, c)
	}
}

func TestConcurrencyCancellationAndCleanup(t *testing.T) {
	c := testConfig(t)
	c.concurrency = 1
	started := make(chan struct{})
	done := make(chan struct{})
	w := newWorker(c, func(ctx context.Context, path string, s selection) result {
		close(started)
		<-ctx.Done()
		return s.response("error", "canceled")
	})
	ctx, cancel := context.WithCancel(context.Background())
	r := httptest.NewRequest("POST", "/validate?format=pdf", strings.NewReader("pdf")).WithContext(ctx)
	r.Header.Set("Authorization", "Bearer "+c.token)
	go func() { defer close(done); w.ServeHTTP(httptest.NewRecorder(), r) }()
	<-started
	out := request(w, "POST", "/validate?format=pdf", "pdf", c.token)
	if out.Code != 429 {
		t.Fatal(out.Code)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("cancellation failed")
	}
	assertClean(t, c)
}

func TestTimeoutAndOverride(t *testing.T) {
	c := testConfig(t)
	c.validationTimeout = 10 * time.Millisecond
	w := newWorker(c, func(ctx context.Context, path string, s selection) result {
		<-ctx.Done()
		return s.response("error", "timeout")
	})
	out := request(w, "POST", "/validate?format=pdf", "x", c.token)
	if out.Code != 504 {
		t.Fatal(out.Code)
	}
	assertClean(t, c)
	w.validate = func(ctx context.Context, path string, s selection) result {
		deadline, _ := ctx.Deadline()
		if left := time.Until(deadline); left < 299*time.Second || left > 300*time.Second {
			t.Errorf("override: %s", left)
		}
		return s.response("valid", "ok")
	}
	out = request(w, "POST", "/validate?format=pdf&timeout_seconds=300", "x", c.token)
	if out.Code != 200 {
		t.Fatal(out.Code)
	}
}

func TestSlowUploadDeadline(t *testing.T) {
	c := testConfig(t)
	c.uploadTimeout = 50 * time.Millisecond
	w := newWorker(c, func(context.Context, string, selection) result { t.Error("validator ran"); return result{} })
	server := httptest.NewServer(w)
	defer server.Close()
	conn, err := net.Dial("tcp", strings.TrimPrefix(server.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	fmt.Fprintf(conn, "POST /validate?format=pdf HTTP/1.1\r\nHost: test\r\nAuthorization: Bearer %s\r\nContent-Length: 20\r\nConnection: close\r\n\r\nx", c.token)
	data, err := io.ReadAll(conn)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "408 Request Timeout") {
		t.Fatalf("%s", data)
	}
	assertClean(t, c)
}

func TestHealth(t *testing.T) {
	c := testConfig(t)
	w := newWorker(c, nil)
	if out := request(w, "GET", "/health", "", ""); out.Code != 401 {
		t.Fatal(out.Code)
	}
	if out := request(w, "GET", "/health", "", c.token); out.Code != 503 {
		t.Fatal(out.Code)
	}
	bin := filepath.Join(t.TempDir(), "bin")
	if err := os.WriteFile(bin, []byte("test"), 0700); err != nil {
		t.Fatal(err)
	}
	w.cfg.pdfBin = bin
	w.cfg.officeBin = bin
	w.cfg.sandbox = bin
	out := request(w, "GET", "/health", "", c.token)
	if out.Code != 200 || !strings.Contains(out.Body.String(), officeVersion) || !strings.Contains(out.Body.String(), `"ready":true`) {
		t.Fatal(out.Code, out.Body.String())
	}
	_ = os.Remove(bin)
	if out := request(w, "GET", "/health", "", c.token); out.Code != 503 {
		t.Fatal(out.Code)
	}
}

func TestConfigLimits(t *testing.T) {
	t.Setenv("VALIDATION_WORKER_TOKEN", strings.Repeat("a", 32))
	t.Setenv("VALIDATION_WORKER_CONCURRENCY", "5")
	if _, err := loadConfig(); err == nil {
		t.Fatal("accepted >4")
	}
	t.Setenv("VALIDATION_WORKER_CONCURRENCY", "4")
	if _, err := loadConfig(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VALIDATION_WORKER_CONCURRENCY", "")
	c, err := loadConfig()
	if err != nil || c.concurrency != 2 {
		t.Fatal(c, err)
	}
	t.Setenv("VALIDATION_WORKER_TOKEN", "")
	if _, err := loadConfig(); err == nil {
		t.Fatal("accepted empty token")
	}
}
