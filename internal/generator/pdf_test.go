package generator

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGeneratePDFFileProducesPdfcpuValidDocument(t *testing.T) {
	outputDir := t.TempDir()
	g := &Generator{outputPath: outputDir}
	filename := "valid.pdf"

	if err := g.GeneratePDFFile(filename, 0.001); err != nil {
		t.Fatalf("expected generated PDF to pass pdfcpu validation: %v", err)
	}
	info, err := os.Stat(filepath.Join(outputDir, filename))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() < 1024 {
		t.Fatalf("expected PDF to preserve the minimum requested size, got %d bytes", info.Size())
	}
}
