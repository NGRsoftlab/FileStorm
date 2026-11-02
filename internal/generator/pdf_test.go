package generator

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

func TestPDFLayoutTrailerAndStreamBoundary(t *testing.T) {
	for _, size := range []int64{0, 1, 39, 40, 41, 1024, 531245} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			prefix, suffix := buildPDFParts(size)
			var doc bytes.Buffer
			doc.Write(prefix)
			if err := writePDFPayload(&doc, size); err != nil {
				t.Fatal(err)
			}
			doc.Write(suffix)
			data := doc.Bytes()
			if !bytes.HasSuffix(data, []byte("\n%%EOF\n")) {
				t.Fatal("missing double-percent EOF trailer")
			}
			if !bytes.HasPrefix(suffix, []byte("\nendstream\n")) {
				t.Fatal("stream must end on a separate line")
			}
			start := bytes.LastIndex(data, []byte("startxref\n"))
			if start < 0 {
				t.Fatal("missing startxref")
			}
			offset, err := strconv.Atoi(strings.Split(string(data[start+10:]), "\n")[0])
			if err != nil || offset < 0 || offset >= len(data) || !bytes.HasPrefix(data[offset:], []byte("xref\n")) {
				t.Fatal("incorrect xref offset", offset, err)
			}
		})
	}
}

func TestGeneratedPDFSizesAndStrictValidation(t *testing.T) {
	for _, size := range []float64{0.001, 0.1, 1, 5.066151} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			dir := t.TempDir()
			g := &Generator{outputPath: dir}
			if err := g.GeneratePDFFile("test.pdf", size); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "test.pdf")
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.HasSuffix(data, []byte("\n%%EOF\n")) {
				t.Fatal("invalid PDF trailer")
			}
			if int64(len(data)) < sizeMBToBytes(size) {
				t.Fatal("PDF smaller than requested")
			}
			conf := model.NewDefaultConfiguration()
			conf.ValidationMode = model.ValidationStrict
			if err := api.ValidateFile(path, conf); err != nil {
				t.Fatal(err)
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 1 {
				t.Fatal("temporary files left behind", err)
			}
		})
	}
}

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

func TestPDFPublicationFailureCleansStaging(t *testing.T) {
	dir := t.TempDir()
	g := &Generator{outputPath: dir}
	if err := os.Mkdir(filepath.Join(dir, "blocked.pdf"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := g.GeneratePDFFile("blocked.pdf", 0.001); err == nil {
		t.Fatal("expected publication to fail on a directory")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "blocked.pdf" {
		t.Fatal("staging files were not cleaned up", err)
	}
}
