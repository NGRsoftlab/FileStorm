package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

const pdfVersion = "v0.15.0"
const officeVersion = "2.1.3+326f9071a692168952bc4cb2cd9c91412ec6dcba"

type config struct {
	token, addr, tempDir, pdfBin, officeBin, sandbox string
	maxBytes                                         int64
	concurrency, maxOutput                           int
	uploadTimeout, validationTimeout                 time.Duration
}

func loadConfig() (config, error) {
	c := config{
		token:     os.Getenv("VALIDATION_WORKER_TOKEN"),
		addr:      env("VALIDATION_WORKER_ADDR", ":8080"),
		tempDir:   env("VALIDATION_WORKER_TMP_DIR", "/tmp"),
		pdfBin:    env("PDFCPU_BIN", "/usr/local/bin/pdfcpu"),
		officeBin: env("OOXML_VALIDATOR_BIN", "/opt/ooxml/OOXMLValidatorCLI"),
		sandbox:   env("VALIDATION_WORKER_SANDBOX", "/usr/local/bin/validator-sandbox"),
	}
	if len(c.token) < 32 || strings.TrimSpace(c.token) != c.token {
		return c, fmt.Errorf("VALIDATION_WORKER_TOKEN must contain at least 32 bytes and no surrounding whitespace")
	}
	var err error
	c.maxBytes, err = integer("VALIDATION_WORKER_MAX_BYTES", 256<<20, 1<<30)
	if err != nil {
		return c, err
	}
	v, err := integer("VALIDATION_WORKER_CONCURRENCY", 2, 4)
	if err != nil {
		return c, err
	}
	c.concurrency = int(v)
	v, err = integer("VALIDATION_WORKER_MAX_OUTPUT_BYTES", 1<<20, 8<<20)
	if err != nil {
		return c, err
	}
	c.maxOutput = int(v)
	v, err = integer("VALIDATION_WORKER_UPLOAD_TIMEOUT_SECONDS", 30, 600)
	if err != nil {
		return c, err
	}
	c.uploadTimeout = time.Duration(v) * time.Second
	v, err = integer("VALIDATION_WORKER_TIMEOUT_SECONDS", 45, 300)
	if err != nil {
		return c, err
	}
	c.validationTimeout = time.Duration(v) * time.Second
	return c, nil
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
func integer(key string, fallback, max int64) (int64, error) {
	s := os.Getenv(key)
	if s == "" {
		return fallback, nil
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v < 1 || v > max {
		return 0, fmt.Errorf("%s must be an integer from 1 to %d", key, max)
	}
	return v, nil
}
