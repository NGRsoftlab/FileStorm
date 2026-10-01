package main

import (
	"context"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseOffice(t *testing.T) {
	s := selection{format: "docx", office: "Office2021"}
	for _, tc := range []struct {
		out  string
		code int
		want string
	}{
		{"[]", 0, "valid"},
		{`[{"Description":"File contains corrupted data.","Path":null,"Id":null,"ErrorType":"OpenXmlPackageException"}]`, 0, "invalid"},
		{`[{"Description":"The element has invalid child element.","Path":{"XPath":"/w:document[1]"},"Id":"Sch_InvalidElementContentExpectingComplex","ErrorType":"Schema"}]`, 0, "invalid"},
		{"Unknown argument", 0, "error"}, {"null", 0, "error"}, {"", 0, "error"}, {"{}", 0, "error"}, {"[{}]", 0, "error"}, {"[] trailing", 0, "error"}, {"[]", 1, "error"},
	} {
		if got := parseOffice(s, tc.code, tc.out, ""); got.Status != tc.want {
			t.Errorf("%q => %+v", tc.out, got)
		}
	}
}

func TestParsePDF(t *testing.T) {
	s := selection{format: "pdf"}
	for _, tc := range []struct {
		out  string
		code int
		want string
	}{
		{"validating(mode=strict) input.pdf ...\nvalidation ok\n", 0, "valid"},
		{"", 0, "error"}, {"pdfcpu: please provide the correct password", 1, "password_required"},
		{"validation error: missing required entry", 1, "invalid"}, {"panic: failure", 2, "error"}, {"", 1, "error"},
	} {
		if got := parsePDF(s, tc.code, tc.out, ""); got.Status != tc.want {
			t.Errorf("%q => %+v", tc.out, got)
		}
	}
}

func TestOutputBudget(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b := &outputBudget{remaining: 4, cancel: cancel}
	one, two := &outputBuffer{budget: b}, &outputBuffer{budget: b}
	_, _ = one.Write([]byte("123"))
	_, _ = two.Write([]byte("456"))
	if one.String()+two.String() != "1234" || !b.exceeded || ctx.Err() == nil {
		t.Fatal("output limit failed")
	}
}

func TestOutputBudgetViaCopy(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b := &outputBudget{remaining: 4, cancel: cancel}
	out := &outputBuffer{budget: b}
	// Hide the source WriterTo so io.Copy must exercise the destination path.
	_, err := io.Copy(out, struct{ io.Reader }{strings.NewReader("123456")})
	if err != nil || out.String() != "1234" || !b.exceeded || ctx.Err() == nil {
		t.Fatal("io.Copy bypassed the output budget", out.String(), err)
	}
}

func TestProcessTimeoutAndOutputLimit(t *testing.T) {
	for _, mode := range []string{"timeout", "output", "token"} {
		t.Run(mode, func(t *testing.T) {
			c := testConfig(t)
			c.maxOutput = 100
			body := "#!/bin/sh\nsleep 30 &\nwait\n"
			if mode == "output" {
				body = "#!/bin/sh\nwhile true; do printf 0123456789; done\n"
			}
			if mode == "token" {
				body = "#!/bin/sh\nif [ -n \"$VALIDATION_WORKER_TOKEN\" ]; then exit 1; fi\nprintf 'validation ok\\n'\n"
				t.Setenv("VALIDATION_WORKER_TOKEN", c.token)
			}
			c.pdfBin = filepath.Join(t.TempDir(), "fake")
			if err := os.WriteFile(c.pdfBin, []byte(body), 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "input.pdf")
			if err := os.WriteFile(path, []byte("pdf"), 0600); err != nil {
				t.Fatal(err)
			}
			deadline := 5 * time.Second
			if mode == "timeout" {
				deadline = 500 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(context.Background(), deadline)
			defer cancel()
			start := time.Now()
			out := c.runValidator(ctx, path, selection{format: "pdf", mode: "strict"})
			want := "error"
			if mode == "token" {
				want = "valid"
			}
			if out.Status != want || time.Since(start) > deadline+2*time.Second {
				t.Fatal(out, time.Since(start))
			}
			if mode == "output" && !strings.Contains(out.Details, "output limit") {
				t.Fatal(out)
			}
		})
	}
}

func TestOfficeEncryptionDetection(t *testing.T) {
	data := make([]byte, 1024)
	copy(data, []byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1})
	binary.LittleEndian.PutUint16(data[30:], 9)
	for i, name := range []string{"EncryptionInfo", "EncryptedPackage"} {
		e := data[512+i*128:]
		for j, ch := range name {
			binary.LittleEndian.PutUint16(e[j*2:], uint16(ch))
		}
		binary.LittleEndian.PutUint16(e[64:], uint16((len(name)+1)*2))
		e[66] = 2
	}
	path := filepath.Join(t.TempDir(), "encrypted.docx")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if out, ok := inspectOfficeContainer(path, selection{format: "docx"}); !ok || out.Status != "password_required" {
		t.Fatal(out, ok)
	}
	if err := os.WriteFile(path, data[:512], 0600); err != nil {
		t.Fatal(err)
	}
	if out, ok := inspectOfficeContainer(path, selection{format: "docx"}); !ok || out.Status != "unsupported" {
		t.Fatal(out, ok)
	}
}
