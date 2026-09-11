package generator

import (
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerateMaliciousFileCopiesSampleWithTimestampAndCounter(t *testing.T) {
	sampleDir := t.TempDir()
	outputDir := t.TempDir()
	sourcePath := filepath.Join(sampleDir, "sample.pdf")
	want := []byte("malicious test fixture")
	if err := os.WriteFile(sourcePath, want, 0600); err != nil {
		t.Fatal(err)
	}

	g := &Generator{
		outputPath: outputDir,
		maliciousFiles: map[string][]string{
			"pdf": {sourcePath},
		},
	}
	filename, err := g.generateMaliciousFile("pdf", 7, rand.New(rand.NewSource(1)))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(filename, "malicious_sample_") || !strings.HasSuffix(filename, "_000007.pdf") {
		t.Fatalf("unexpected malicious filename: %s", filename)
	}
	got, err := os.ReadFile(filepath.Join(outputDir, filename))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("sample content changed: got %q, want %q", got, want)
	}
}

func TestLoadMaliciousSamplesFromArchiveLayout(t *testing.T) {
	samples := loadMaliciousSamples(filepath.Join("..", "..", "configs", "malicious"))
	for _, format := range []string{"doc", "pdf", "xlsx"} {
		if len(samples[format]) == 0 {
			t.Fatalf("expected malicious samples for %s", format)
		}
	}
}
