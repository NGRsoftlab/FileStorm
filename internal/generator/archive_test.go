package generator

import (
	"archive/zip"
	"bytes"
	"testing"
)

func TestBuildNestedPlainArchive(t *testing.T) {
	content, err := buildNestedArchive(1, 2, "")
	if err != nil {
		t.Fatalf("build nested archive: %v", err)
	}

	reader, err := zip.NewReader(bytes.NewReader(content), int64(len(content)))
	if err != nil {
		t.Fatalf("open outer archive: %v", err)
	}
	if len(reader.File) != 1 {
		t.Fatalf("expected one outer entry, got %d", len(reader.File))
	}
	if reader.File[0].Name != "archive_level_2.zip" {
		t.Fatalf("unexpected outer entry name: %s", reader.File[0].Name)
	}
}

func TestBuildPasswordArchiveHasEncryptionFlag(t *testing.T) {
	content, err := buildNestedArchive(1, 1, "secret")
	if err != nil {
		t.Fatalf("build password archive: %v", err)
	}

	reader, err := zip.NewReader(bytes.NewReader(content), int64(len(content)))
	if err != nil {
		t.Fatalf("open password archive structure: %v", err)
	}
	if len(reader.File) != 1 {
		t.Fatalf("expected one entry, got %d", len(reader.File))
	}
	if reader.File[0].Flags&1 == 0 {
		t.Fatal("expected encrypted flag on password archive entry")
	}
}
