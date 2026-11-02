package validation

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

// This test intentionally uses OpenRemote and the real HTTP Worker, with no
// replacement connectors, validators, or HTTP transports. It never starts Docker.
func TestValidationIntegrationSFTPWorkerPersistence(t *testing.T) {
	address := os.Getenv("VALIDATION_INTEGRATION_WORKER_URL")
	token := os.Getenv("VALIDATION_INTEGRATION_WORKER_TOKEN")
	if address == "" || token == "" {
		t.Skip("set VALIDATION_INTEGRATION_WORKER_URL and VALIDATION_INTEGRATION_WORKER_TOKEN to run against a real worker")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	worker := NewWorker(address, token)
	t.Cleanup(worker.Client.CloseIdleConnections)
	if err := worker.Health(ctx); err != nil {
		t.Fatalf("integration worker is not ready: %v", err)
	}

	sftpServer := newRemoteTestServer(t)
	fixtures := map[string][]byte{
		"valid.pdf":         validationIntegrationPDF(),
		"invalid.pdf":       []byte("This harmless fixture is deliberately not a PDF.\n"),
		"office/valid.docx": validationIntegrationDOCX(t),
	}
	originals := make(map[string]os.FileInfo, len(fixtures))
	for name, data := range fixtures {
		full := sftpServer.put(t, name, data)
		// Exercise SFTP v3's loss of sub-second timestamp precision.
		mtime := time.Unix(1700000000, 123456789)
		if err := os.Chtimes(full, mtime, mtime); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(full)
		if err != nil {
			t.Fatal(err)
		}
		originals[name] = info
	}
	downloadDir := t.TempDir()
	assertClean := func() {
		t.Helper()
		entries, err := os.ReadDir(downloadDir)
		if err != nil {
			t.Errorf("read temporary download directory: %v", err)
		} else if len(entries) != 0 {
			t.Errorf("temporary downloads were not removed: %d entries remain", len(entries))
		}
		seen := 0
		err = filepath.WalkDir(sftpServer.root, func(full string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() {
				return nil
			}
			seen++
			name, err := filepath.Rel(sftpServer.root, full)
			if err != nil {
				return err
			}
			name = filepath.ToSlash(name)
			before, exists := originals[name]
			if !exists {
				t.Errorf("unexpected file created on SFTP source: %q", name)
				return nil
			}
			after, err := os.Lstat(full)
			if err != nil {
				return err
			}
			data, err := os.ReadFile(full)
			if err != nil {
				return err
			}
			if !bytes.Equal(data, fixtures[name]) || !os.SameFile(before, after) || before.Size() != after.Size() || before.Mode() != after.Mode() || !before.ModTime().Equal(after.ModTime()) {
				t.Errorf("SFTP source changed: %q", name)
			}
			return nil
		})
		if err != nil {
			t.Errorf("inspect original fixtures: %v", err)
		}
		if seen != len(fixtures) {
			t.Errorf("source file count changed: got %d, want %d", seen, len(fixtures))
		}
	}
	// Also check on failure, after service shutdown and before fixture cleanup.
	t.Cleanup(assertClean)

	storeDir := t.TempDir()
	store, err := OpenStore(storeDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if store != nil {
			if err := store.Close(); err != nil {
				t.Errorf("close integration store: %v", err)
			}
		}
	})
	service, err := NewService(ctx, store, worker, downloadDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if service != nil {
			service.Close()
		}
	})
	c := DefaultConfig()
	c.Host, c.Port, c.Username = sftpServer.config.Host, sftpServer.config.Port, sftpServer.config.Username
	c.AuthMethod, c.Password, c.Fingerprint = sftpServer.config.AuthMethod, sftpServer.config.Password, sftpServer.config.Fingerprint
	c.Folders = []string{sftpServer.root}
	c.Recursive, c.AutoEnabled = true, false
	c.PDFEnabled, c.OfficeEnabled, c.PDFMode = true, true, "strict"
	c.OfficeVersions = []string{"Office2007", "Office2010", "Office2013", "Office2016", "Office2019", "Office2021", "Microsoft365"}
	c.SettleSeconds, c.Workers, c.MaxFileMB, c.TimeoutSeconds = 1, 1, 1, 120
	if err := service.Save(c); err != nil {
		t.Fatalf("save integration configuration: %v", err)
	}
	if err := service.Scan(); err != nil {
		t.Fatalf("start integration scan: %v", err)
	}
	state := waitValidationIntegrationScan(t, ctx, service)
	if state.Checked != len(fixtures) || state.Scanned != len(fixtures) || state.Queued != 0 {
		t.Errorf("unexpected scan counters: scanned=%d checked=%d queued=%d", state.Scanned, state.Checked, state.Queued)
	}
	assertClean()
	rows, err := service.Results()
	if err != nil {
		t.Fatal(err)
	}
	byPath := make(map[string]Result, len(rows))
	for _, row := range rows {
		if _, duplicate := byPath[row.Path]; duplicate {
			t.Errorf("duplicate result for %q", row.Name)
		}
		byPath[row.Path] = row
	}
	if len(rows) != len(fixtures) {
		t.Errorf("persisted %d results, want %d", len(rows), len(fixtures))
	}
	for name, data := range fixtures {
		t.Run(name, func(t *testing.T) {
			full := filepath.Join(sftpServer.root, filepath.FromSlash(name))
			row, exists := byPath[full]
			if !exists {
				t.Fatal("missing persisted result")
			}
			wantStatus, wantValidator := "valid", "pdfcpu"
			profiles := []string{"strict"}
			if name == "invalid.pdf" {
				wantStatus = "invalid"
			}
			if name == "office/valid.docx" {
				wantValidator, profiles = "OOXML-Validator", c.OfficeVersions
			}
			if row.Status != wantStatus {
				t.Errorf("status=%q, want %q; checks=%+v", row.Status, wantStatus, row.Checks)
			}
			sum := sha256.Sum256(data)
			wantMTime := originals[name].ModTime().Truncate(time.Second)
			if row.SHA256 != hex.EncodeToString(sum[:]) || row.Size != int64(len(data)) || !row.MTime.Equal(wantMTime) {
				t.Error("persisted hash, size, or modification time does not match the SFTP original")
			}
			if row.ID != resultID(scope(c), full) || row.Scope != scope(c) || row.Policy != policy(c) || row.CheckedAt == nil || row.CheckedAt.IsZero() {
				t.Error("result identity, cache metadata, or checked timestamp was not persisted")
			}
			if len(row.Checks) != len(profiles) {
				t.Fatalf("got %d checks, want %d; checks=%+v", len(row.Checks), len(profiles), row.Checks)
			}
			for i, profile := range profiles {
				check := row.Checks[i]
				if check.Profile != profile || check.Status != wantStatus || check.Validator != wantValidator || check.Version == "" {
					t.Errorf("profile %q: unexpected real-worker result %+v", profile, check)
				}
			}
		})
	}
	if sftpServer.passwordAttempts.Load() < int64(1+len(fixtures)) {
		t.Error("service did not use real SSH authentication for listing and downloads")
	}
	if t.Failed() {
		return
	}

	// Closing and reopening the database proves persistence, including the private
	// scope/policy fields needed to avoid revalidating unchanged files after restart.
	service.Close()
	service = nil
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store = nil
	store, err = OpenStore(storeDir)
	if err != nil {
		t.Fatal(err)
	}
	service, err = NewService(ctx, store, worker, downloadDir)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := service.Results()
	if err != nil {
		t.Fatal(err)
	}
	if len(restored) != len(rows) {
		t.Fatalf("result count changed after reopening the database: %d vs %d", len(restored), len(rows))
	}
	for _, row := range restored {
		if !reflect.DeepEqual(row, byPath[row.Path]) {
			t.Errorf("persisted result changed after reopening the database: %q", row.Name)
		}
	}
	if err := service.Scan(); err != nil {
		t.Fatal(err)
	}
	state = waitValidationIntegrationScan(t, ctx, service)
	if state.Scanned != len(fixtures) || state.Checked != 0 {
		t.Errorf("restart did not reuse persisted results: scanned=%d checked=%d", state.Scanned, state.Checked)
	}
	afterCache, err := service.Results()
	if err != nil {
		t.Fatal(err)
	}
	if len(afterCache) != len(rows) {
		t.Error("cached scan changed result count")
	}
	for _, row := range afterCache {
		if !reflect.DeepEqual(row, byPath[row.Path]) {
			t.Errorf("cached scan changed result or checked timestamp: %q", row.Name)
		}
	}
	assertClean()
}

func waitValidationIntegrationScan(t *testing.T, ctx context.Context, service *Service) Status {
	t.Helper()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		service.mu.Lock()
		state := service.state
		service.mu.Unlock()
		if !state.Running {
			if state.LastError != "" || state.LastFinished == nil {
				t.Fatalf("integration scan did not finish successfully: %s", state.LastError)
			}
			return state
		}
		select {
		case <-ctx.Done():
			service.Cancel()
			t.Fatalf("integration scan exceeded its deadline: %v", ctx.Err())
		case <-ticker.C:
		}
	}
}

func validationIntegrationPDF() []byte {
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	bodies := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << >> >>",
	}
	offsets := make([]int, len(bodies))
	for i, body := range bodies {
		offsets[i] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 4\n0000000000 65535 f \n")
	for _, offset := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size 4 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xref)
	return out.Bytes()
}

func validationIntegrationDOCX(t *testing.T) []byte {
	t.Helper()
	parts := []struct{ name, body string }{
		{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`},
		{"_rels/.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`},
		{"word/document.xml", `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>Harmless validation integration fixture.</w:t></w:r></w:p></w:body></w:document>`},
	}
	var out bytes.Buffer
	archive := zip.NewWriter(&out)
	for _, part := range parts {
		entry, err := archive.Create(part.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(entry, part.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// Fixture sanity checks run without a worker; Office schema/profile validation
// remains the responsibility of the gated real-worker test above.
func TestValidationFixtureDocuments(t *testing.T) {
	conf := model.NewDefaultConfiguration()
	conf.ValidationMode = model.ValidationStrict
	if err := api.Validate(bytes.NewReader(validationIntegrationPDF()), conf); err != nil {
		t.Fatalf("valid PDF fixture failed strict validation: %v", err)
	}
	docx := validationIntegrationDOCX(t)
	archive, err := zip.NewReader(bytes.NewReader(docx), int64(len(docx)))
	if err != nil {
		t.Fatal(err)
	}
	if len(archive.File) != 3 {
		t.Fatalf("DOCX has %d parts, want 3", len(archive.File))
	}
	for _, entry := range archive.File {
		reader, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		decoder := xml.NewDecoder(reader)
		for {
			_, err = decoder.Token()
			if err != nil {
				break
			}
		}
		closeErr := reader.Close()
		if err != io.EOF || closeErr != nil {
			t.Fatalf("invalid XML/ZIP fixture part %q: parse=%v close=%v", entry.Name, err, closeErr)
		}
	}
}
