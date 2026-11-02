package main

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func integrationConfig(t *testing.T) config {
	t.Helper()
	if os.Getenv("INTEGRATION") != "1" {
		t.Skip("set INTEGRATION=1 with real pinned CLI paths")
	}
	c := testConfig(t)
	c.pdfBin = os.Getenv("PDFCPU_BIN")
	c.officeBin = os.Getenv("OOXML_VALIDATOR_BIN")
	c.sandbox = os.Getenv("SANDBOX_BIN")
	c.validationTimeout = 30 * time.Second
	for _, path := range []string{c.pdfBin, c.officeBin} {
		if !executableReady(path) {
			t.Fatalf("missing integration CLI: %s", path)
		}
	}
	return c
}

func pdfFixture() []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	offsets := []int{0}
	for i, body := range []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << >> >>"} {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 4\n0000000000 65535 f \n")
	for _, off := range offsets[1:] {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size 4 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xref)
	return b.Bytes()
}

func officeFixture(t *testing.T, format string, invalid bool) []byte {
	t.Helper()
	part, contentType, body := "word/document.xml", "application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml", `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p/></w:body></w:document>`
	if invalid {
		body = strings.Replace(body, "<w:p/>", "<w:invalid/>", 1)
	}
	if format == "xlsx" {
		part = "xl/workbook.xml"
		contentType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"
		body = `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="Sheet1" sheetId="1" r:id="rId1"/></sheets></workbook>`
	}
	if format == "pptx" {
		part = "ppt/presentation.xml"
		contentType = "application/vnd.openxmlformats-officedocument.presentationml.presentation.main+xml"
		body = `<p:presentation xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><p:sldMasterIdLst><p:sldMasterId id="2147483648" r:id="rId1"/></p:sldMasterIdLst><p:notesSz cx="6858000" cy="9144000"/></p:presentation>`
	}
	files := map[string]string{
		"[Content_Types].xml": `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Override PartName="/` + part + `" ContentType="` + contentType + `"/></Types>`,
		"_rels/.rels":         `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="` + part + `"/></Relationships>`,
		part:                  body,
	}
	if format == "xlsx" {
		files["[Content_Types].xml"] = strings.Replace(files["[Content_Types].xml"], "</Types>", `<Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/></Types>`, 1)
		files["xl/_rels/workbook.xml.rels"] = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`
		files["xl/worksheets/sheet1.xml"] = `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData/></worksheet>`
	}
	if format == "pptx" {
		files["[Content_Types].xml"] = strings.Replace(files["[Content_Types].xml"], "</Types>", `<Override PartName="/ppt/slideMasters/slideMaster1.xml" ContentType="application/vnd.openxmlformats-officedocument.presentationml.slideMaster+xml"/></Types>`, 1)
		files["ppt/_rels/presentation.xml.rels"] = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/slideMaster" Target="slideMasters/slideMaster1.xml"/></Relationships>`
		files["ppt/slideMasters/slideMaster1.xml"] = `<p:sldMaster xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main"><p:cSld><p:spTree><p:nvGrpSpPr><p:cNvPr id="1" name=""/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr/></p:spTree></p:cSld><p:clrMap accent1="accent1" accent2="accent2" accent3="accent3" accent4="accent4" accent5="accent5" accent6="accent6" bg1="lt1" bg2="lt2" folHlink="folHlink" hlink="hlink" tx1="dk1" tx2="dk2"/></p:sldMaster>`
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, data := range files {
		f, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func writeFixture(t *testing.T, format string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "input."+format)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRealPDF(t *testing.T) {
	c := integrationConfig(t)
	for _, mode := range []string{"strict", "relaxed"} {
		out := c.runValidator(context.Background(), writeFixture(t, "pdf", pdfFixture()), selection{format: "pdf", mode: mode})
		if out.Status != "valid" {
			t.Fatalf("%s: %+v", mode, out)
		}
		t.Logf("%s: %+v", mode, out)
	}
	out := c.runValidator(context.Background(), writeFixture(t, "pdf", []byte("not a pdf")), selection{format: "pdf", mode: "strict"})
	if out.Status != "invalid" {
		t.Fatal(out)
	}
	t.Logf("malformed: %+v", out)
	path := writeFixture(t, "pdf", pdfFixture())
	encrypted := filepath.Join(t.TempDir(), "encrypted.pdf")
	cmd := exec.Command(c.pdfBin, "encrypt", "--conf", "disable", "--offline", "--upw", "integration-user", "--opw", "integration-owner", path, encrypted)
	if raw, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create encrypted fixture: %s: %v", raw, err)
	}
	out = c.runValidator(context.Background(), encrypted, selection{format: "pdf", mode: "strict"})
	if out.Status != "password_required" {
		t.Fatal(out)
	}
	t.Logf("encrypted: %+v", out)
}

func TestRealOffice(t *testing.T) {
	c := integrationConfig(t)
	for version := range officeVersions {
		for _, format := range []string{"docx", "xlsx", "pptx"} {
			t.Run(format+"/"+version, func(t *testing.T) {
				out := c.runValidator(context.Background(), writeFixture(t, format, officeFixture(t, format, false)), selection{format: format, office: version})
				if out.Status != "valid" {
					t.Fatal(out)
				}
			})
		}
	}
	for _, data := range [][]byte{officeFixture(t, "docx", true), []byte("not a zip")} {
		path := writeFixture(t, "docx", data)
		// This is the key upstream contract: invalid packages and schema violations
		// both print JSON errors while returning process exit code zero.
		cmd := exec.Command(c.officeBin, path, "Office2021")
		raw, err := cmd.Output()
		if err != nil {
			t.Fatalf("unexpected upstream exit: %v", err)
		}
		t.Logf("OOXML invalid fixture exit=0 stdout=%s", raw)
		out := parseOffice(selection{format: "docx", office: "Office2021"}, 0, string(raw), "")
		if out.Status != "invalid" {
			t.Fatal(out)
		}
		out = c.runValidator(context.Background(), path, selection{format: "docx", office: "Office2021"})
		if out.Status != "invalid" {
			t.Fatal(out)
		}
	}
	cmd := exec.Command(c.officeBin, "/does-not-exist.docx", "Office2021")
	raw, err := cmd.Output()
	if err != nil {
		t.Fatalf("expected upstream to swallow argument/file exception: %v", err)
	}
	if out := parseOffice(selection{format: "docx"}, 0, string(raw), ""); out.Status != "error" {
		t.Fatal(out)
	}
	t.Logf("OOXML missing fixture exit=0 stdout=%s", raw)
}

func TestRealHTTP(t *testing.T) {
	c := integrationConfig(t)
	c.maxBytes = 1 << 20
	w := newWorker(c, nil)
	out := request(w, "POST", "/validate?format=docx&office_version=Office2021&timeout_seconds=5", string(officeFixture(t, "docx", false)), c.token)
	if out.Code != 200 || decode(t, out).Status != "valid" {
		t.Fatal(out.Code, out.Body.String())
	}
	assertClean(t, c)
	out = request(w, "POST", "/validate?format=pdf&pdf_mode=strict", string(pdfFixture()), c.token)
	if out.Code != 200 || decode(t, out).Status != "valid" {
		t.Fatal(out.Code, out.Body.String())
	}
	assertClean(t, c)
}

func TestSandboxBlocksNetwork(t *testing.T) {
	if os.Getenv("SANDBOX_PROBE") == "1" {
		fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, 0)
		if fd >= 0 {
			_ = syscall.Close(fd)
		}
		if err != syscall.EPERM {
			t.Fatalf("network syscall was not blocked: %v", err)
		}
		return
	}
	if os.Getenv("SANDBOX_BIN") == "" {
		t.Skip("Linux sandbox probe runs inside Docker build")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Getenv("SANDBOX_BIN"), "5", "1048576", exe, "-test.run=^TestSandboxBlocksNetwork$")
	cmd.Env = []string{"SANDBOX_PROBE=1"}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sandbox: %v %s", err, out)
	}
}

func TestSandboxFileLimit(t *testing.T) {
	if os.Getenv("SANDBOX_FILE_PROBE") == "1" {
		f, err := os.CreateTemp("", "sandbox-file-limit-")
		if err != nil {
			t.Fatal(err)
		}
		defer os.Remove(f.Name())
		defer f.Close()
		if err := f.Truncate(2 << 20); !errors.Is(err, syscall.EFBIG) {
			t.Fatalf("file-size limit not enforced: %v", err)
		}
		info, err := f.Stat()
		if err != nil || info.Size() != 0 {
			t.Fatal("failed truncate changed file size", err)
		}
		return
	}
	if os.Getenv("SANDBOX_BIN") == "" {
		t.Skip("Linux file-size probe runs inside Docker build")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Getenv("SANDBOX_BIN"), "5", "1048576", exe, "-test.run=^TestSandboxFileLimit$")
	cmd.Env = []string{"SANDBOX_FILE_PROBE=1"}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sandbox file-size limit: %v %s", err, out)
	}
}
