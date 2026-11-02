package generator

import (
	"encoding/binary"
	"file-generator/internal/models"
	"math/rand"
	"strings"
	"testing"
)

func TestGenerateFilenameUsesProvidedCounter(t *testing.T) {
	first := generateFilename("binary", 1, "", "")
	second := generateFilename("json", 2, "", "")
	executable := generateFilename("exe", 3, "", "")
	archive := generateFilename("zip_password", 1, "abc123", models.ArchivePasswordModeDynamic)

	if !strings.HasSuffix(first, "_000001.bin") {
		t.Fatalf("expected first binary file counter to start at 000001, got %s", first)
	}
	if !strings.HasSuffix(second, "_000002.json") {
		t.Fatalf("expected second json file counter to be 000002, got %s", second)
	}
	if !strings.HasSuffix(executable, "_000003.exe") {
		t.Fatalf("expected executable filename to use .exe extension, got %s", executable)
	}
	if !strings.HasSuffix(archive, "_abc123_000001.zip") {
		t.Fatalf("expected dynamic archive filename to include password before counter, got %s", archive)
	}
}

func TestSizeMBToBytesSupportsSubMegabyteValues(t *testing.T) {
	if got := sizeMBToBytes(0.001); got != 1049 {
		t.Fatalf("expected 0.001 MB to round to 1049 bytes, got %d", got)
	}
	if got := sizeMBToBytes(0.0000001); got != 1 {
		t.Fatalf("expected tiny positive size to produce at least one byte, got %d", got)
	}
}

func TestResolveArchivePassword(t *testing.T) {
	g := &Generator{passwordList: []string{"one"}}
	rng := rand.New(rand.NewSource(1))
	if got := g.resolveArchivePassword("static-password", models.ArchivePasswordModeStatic, 10, rng); got != "static-password" {
		t.Fatalf("expected static password, got %s", got)
	}
	if got := g.resolveArchivePassword("ignored", models.ArchivePasswordModeDynamic, 10, rng); got != "one" {
		t.Fatalf("expected dynamic password from list, got %s", got)
	}
}

func TestSanitizeFilenamePart(t *testing.T) {
	if got := sanitizeFilenamePart("pa/ss word!"); got != "pa_ss_word" {
		t.Fatalf("expected sanitized filename part, got %s", got)
	}
}

func TestBuildPEHeader(t *testing.T) {
	header := buildPEHeader()
	if string(header[:2]) != "MZ" {
		t.Fatalf("expected DOS MZ signature, got %q", header[:2])
	}
	peOffset := binary.LittleEndian.Uint32(header[0x3c:])
	if string(header[peOffset:peOffset+4]) != "PE\x00\x00" {
		t.Fatalf("expected PE signature at offset %d", peOffset)
	}
}
