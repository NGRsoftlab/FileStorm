package generator

import (
	"fmt"
	"io"
	"log"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const maliciousSamplesRoot = "configs/malicious"

func loadMaliciousSamples(root string) map[string][]string {
	samples := make(map[string][]string)
	// Support both a flat configs/malicious/<format> layout and the original
	// archive layout: configs/malicious/usual-suspects-master/<format>/malicious.
	if archiveRoot := filepath.Join(root, "usual-suspects-master"); isDirectory(archiveRoot) {
		root = archiveRoot
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		log.Printf("[WARN] Failed to load malicious samples from %s: %v", root, err)
		return samples
	}

	for _, formatEntry := range entries {
		if !formatEntry.IsDir() {
			continue
		}
		format := strings.ToLower(formatEntry.Name())
		formatPath := filepath.Join(root, formatEntry.Name())
		maliciousPath := filepath.Join(formatPath, "malicious")
		if isDirectory(maliciousPath) {
			formatPath = maliciousPath
		}
		files, err := os.ReadDir(formatPath)
		if err != nil {
			log.Printf("[WARN] Failed to read malicious format %s: %v", format, err)
			continue
		}
		for _, file := range files {
			if file.IsDir() || strings.ContainsRune(file.Name(), '\uFFFD') {
				continue
			}
			samples[format] = append(samples[format], filepath.Join(formatPath, file.Name()))
		}
	}

	for format, files := range samples {
		log.Printf("[INFO] Loaded %d malicious samples for %s", len(files), format)
	}
	return samples
}

func isDirectory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func (g *Generator) generateMaliciousFile(format string, counter int64, rng *rand.Rand) (string, error) {
	g.mu.RLock()
	samples := append([]string(nil), g.maliciousFiles[format]...)
	g.mu.RUnlock()
	if len(samples) == 0 {
		return "", fmt.Errorf("no samples available for format %s", format)
	}

	sourcePath := samples[rng.Intn(len(samples))]
	sourceName := filepath.Base(sourcePath)
	ext := filepath.Ext(sourceName)
	base := strings.TrimSuffix(sourceName, ext)
	filename := fmt.Sprintf("malicious_%s_%s_%06d%s", sanitizeFilenamePart(base), time.Now().Format("20060102_150405.000000000"), counter, ext)
	if err := g.copyMaliciousSample(sourcePath, filename); err != nil {
		return "", err
	}
	return filename, nil
}

func (g *Generator) copyMaliciousSample(sourcePath, filename string) error {
	if err := g.ensureOutputPath(); err != nil {
		return err
	}
	source, err := os.Open(sourcePath)
	if err != nil {
		return fmt.Errorf("open sample: %w", err)
	}
	defer source.Close()

	destination, err := os.Create(filepath.Join(g.getOutputPath(), filename))
	if err != nil {
		return fmt.Errorf("create output sample: %w", err)
	}
	defer destination.Close()

	if _, err := io.Copy(destination, source); err != nil {
		return fmt.Errorf("copy sample: %w", err)
	}
	return g.finishFile(destination)
}
