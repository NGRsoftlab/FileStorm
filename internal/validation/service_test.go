package validation

import (
	"context"
	"encoding/base64"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func testConfig() Config {
	c := DefaultConfig()
	c.Host = "127.0.0.1"
	c.Username = "reader"
	c.AuthMethod = "password"
	c.Password = "private-password"
	c.Fingerprint = "SHA256:" + base64.RawStdEncoding.EncodeToString(make([]byte, 32))
	c.Folders = []string{"/incoming"}
	c.SettleSeconds = 1
	c.OfficeVersions = []string{"Office2019", "Office2021", "Microsoft365"}
	return c
}

type fakeRemote struct {
	files   []RemoteFile
	changed bool
}

func (r *fakeRemote) List(context.Context) ([]RemoteFile, error) { return r.files, nil }
func (r *fakeRemote) Close() error                               { return nil }
func (r *fakeRemote) Download(_ context.Context, f RemoteFile, w io.Writer, _ int64) error {
	if r.changed {
		return ErrFileChanged
	}
	_, err := io.WriteString(w, strings.Repeat("x", int(f.Size)))
	return err
}

type fakeValidator struct {
	mu       sync.Mutex
	profiles []string
}

func (v *fakeValidator) Health(context.Context) error { return nil }
func (v *fakeValidator) Check(_ context.Context, filename, format, profile string, _ Config) Check {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.profiles = append(v.profiles, profile)
	status := "valid"
	if profile == "Office2019" {
		status = "invalid"
	}
	return Check{Status: status, Profile: profile, Validator: "test", Version: "1", Details: "test result"}
}
func setupService(t *testing.T) (*Service, *Store, *fakeValidator) {
	t.Helper()
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	v := &fakeValidator{}
	s, err := NewService(context.Background(), store, v, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close(); store.Close() })
	if err := s.Save(testConfig()); err != nil {
		t.Fatal(err)
	}
	return s, store, v
}
func waitScan(t *testing.T, s *Service) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		running := s.state.Running
		s.mu.Unlock()
		if !running {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("scan did not finish")
}

func TestMultiProfilePersistentResultsAndRetry(t *testing.T) {
	s, store, v := setupService(t)
	remote := &fakeRemote{files: []RemoteFile{{Path: "/incoming/test.docx", Name: "test.docx", Size: 10, MTime: time.Now()}, {Path: "/incoming/old.doc", Name: "old.doc", Size: 10, MTime: time.Now()}}}
	s.connect = func(context.Context, Config) (Remote, error) { return remote, nil }
	s.RecordSource("task-one", "test.docx", "docx", true)
	if err := s.Scan(); err != nil {
		t.Fatal(err)
	}
	if err := s.Scan(); err != ErrRunning {
		t.Fatal("duplicate scan admitted")
	}
	if err := s.Save(testConfig()); err != ErrRunning {
		t.Fatal("changed config mid-run")
	}
	waitScan(t, s)
	rows, err := s.Results()
	if err != nil {
		t.Fatal(err)
	}
	var row Result
	for _, r := range rows {
		if r.Name == "test.docx" {
			row = r
		}
	}
	if row.Status != "invalid" || len(row.Checks) != 3 || row.SHA256 == "" || row.SourceTaskID != "task-one" || row.SourceStatus != "not_checked" {
		t.Fatalf("invalid result %+v", row)
	}
	if row.Checks[1].Status != "valid" {
		t.Fatal("profile results were merged incorrectly")
	}
	entries, _ := os.ReadDir(s.tempDir)
	if len(entries) != 0 {
		t.Fatal("temporary copies not removed")
	}
	if err := s.Scan(); err != nil {
		t.Fatal(err)
	}
	waitScan(t, s)
	v.mu.Lock()
	count := len(v.profiles)
	v.mu.Unlock()
	if count != 3 {
		t.Fatal("unchanged file rechecked")
	}
	if err := s.Retry(row.ID); err != nil {
		t.Fatal(err)
	}
	waitScan(t, s)
	v.mu.Lock()
	count = len(v.profiles)
	v.mu.Unlock()
	if count != 6 {
		t.Fatal("retry did not run all profiles")
	}
	persisted, _ := store.Results("")
	if len(persisted) != 2 {
		t.Fatal("missing persisted results")
	}
}
func TestChangedFileAndCancellation(t *testing.T) {
	s, _, v := setupService(t)
	r := &fakeRemote{files: []RemoteFile{{Path: "/incoming/a.pdf", Name: "a.pdf", Size: 10, MTime: time.Now()}}, changed: true}
	s.connect = func(context.Context, Config) (Remote, error) { return r, nil }
	if err := s.Scan(); err != nil {
		t.Fatal(err)
	}
	waitScan(t, s)
	rows, _ := s.Results()
	if rows[0].Status != "waiting" || rows[0].CheckedAt != nil {
		t.Fatal(rows)
	}
	v.mu.Lock()
	n := len(v.profiles)
	v.mu.Unlock()
	if n != 0 {
		t.Fatal("validated changing file")
	}
	if err := s.Scan(); err != nil {
		t.Fatal(err)
	}
	s.Cancel()
	waitScan(t, s)
	state, _ := s.Status(context.Background())
	if state.Running || state.LastError != "Проверка отменена" {
		t.Fatal(state)
	}
}

func TestPolicyChangeRechecks(t *testing.T) {
	s, _, v := setupService(t)
	s.connect = func(context.Context, Config) (Remote, error) {
		return &fakeRemote{files: []RemoteFile{{Path: "/incoming/a.pdf", Name: "a.pdf", Size: 10, MTime: time.Unix(100, 0)}}}, nil
	}
	if err := s.Scan(); err != nil {
		t.Fatal(err)
	}
	waitScan(t, s)
	c := testConfig()
	c.PDFMode = "relaxed"
	if err := s.Save(c); err != nil {
		t.Fatal(err)
	}
	if err := s.Scan(); err != nil {
		t.Fatal(err)
	}
	waitScan(t, s)
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.profiles) != 2 || v.profiles[1] != "relaxed" {
		t.Fatal(v.profiles)
	}
}

func TestSourcePDFBaselineOnlySynthetic(t *testing.T) {
	s, store, _ := setupService(t)
	s.RecordSource("a", "sample.pdf", "pdf", true)
	s.RecordSource("a", "generated.pdf", "pdf", false)
	sample, _ := store.Source("sample.pdf")
	generated, _ := store.Source("generated.pdf")
	if sample.Status != "not_checked" || generated.Status != "generator_pdfcpu_strict" {
		t.Fatal(sample, generated)
	}
}

func TestReplacingPrivateKeyClearsOldPassphrase(t *testing.T) {
	s, store, _ := setupService(t)
	c := testConfig()
	c.AuthMethod = "key"
	c.PrivateKey = "encrypted-old-key"
	c.Passphrase = "old-passphrase"
	if err := s.Save(c); err != nil {
		t.Fatal(err)
	}
	c = c.Public()
	if err := s.Save(c); err != nil {
		t.Fatal(err)
	}
	kept, _ := store.Config()
	if kept.Passphrase != "old-passphrase" {
		t.Fatal("blank key should preserve its passphrase")
	}
	c.PrivateKey = "new-unencrypted-key"
	if err := s.Save(c); err != nil {
		t.Fatal(err)
	}
	updated, _ := store.Config()
	if updated.Passphrase != "" || updated.PrivateKey != c.PrivateKey {
		t.Fatal("new unencrypted key retained old passphrase")
	}
}
