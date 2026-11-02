package validation

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestEncryptedConfigAndPersistence(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	c := testConfig()
	c.PrivateKey = "private-key-data"
	c.Passphrase = "secret-phrase"
	if err := s.SaveConfig(c); err != nil {
		t.Fatal(err)
	}
	if err := s.PutResult(Result{ID: "a", Scope: "scope", Policy: "policy", Name: "a.pdf", Status: "valid"}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	data, err := os.ReadFile(filepath.Join(dir, "validation.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{c.Password, c.PrivateKey, c.Passphrase} {
		if bytes.Contains(data, []byte(secret)) {
			t.Fatal("plaintext secret in database")
		}
	}
	for _, name := range []string{"credentials.key", "validation.db"} {
		info, _ := os.Stat(filepath.Join(dir, name))
		if info.Mode().Perm() != 0600 {
			t.Fatal("unsafe permissions")
		}
	}
	s, err = OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.Config()
	if err != nil || got.Password != c.Password {
		t.Fatal(err)
	}
	public, _ := json.Marshal(got.Public())
	for _, secret := range []string{c.Password, c.PrivateKey, c.Passphrase} {
		if bytes.Contains(public, []byte(secret)) {
			t.Fatal("secret in public configuration")
		}
	}
	rows, err := s.Results("scope")
	if err != nil || len(rows) != 1 || rows[0].Policy != "policy" {
		t.Fatal(rows, err)
	}
}

func TestMissingKeyFailsClosed(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if err := os.Remove(filepath.Join(dir, "credentials.key")); err != nil {
		t.Fatal(err)
	}
	if s, err := OpenStore(dir); err == nil {
		s.Close()
		t.Fatal("regenerated lost encryption key")
	}
}
func TestConfigValidation(t *testing.T) {
	c := testConfig()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*Config){func(c *Config) { c.Fingerprint = "" }, func(c *Config) { c.Host = "http://host" }, func(c *Config) { c.Folders = []string{"relative"} }, func(c *Config) { c.OfficeVersions = []string{"Office2021", "Office2021"} }, func(c *Config) { c.Workers = 100 }} {
		bad := testConfig()
		mutate(&bad)
		if bad.Validate() == nil {
			t.Fatal("accepted invalid config")
		}
	}
}
