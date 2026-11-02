package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Both pipes share one budget. Overflow cancels the whole process group.
type outputBudget struct {
	mu        sync.Mutex
	remaining int
	exceeded  bool
	cancel    context.CancelFunc
}
type outputBuffer struct {
	buffer bytes.Buffer
	budget *outputBudget
}

func (b *outputBuffer) String() string { return b.buffer.String() }

func (b *outputBuffer) Write(p []byte) (int, error) {
	b.budget.mu.Lock()
	defer b.budget.mu.Unlock()
	n := len(p)
	keep := min(n, b.budget.remaining)
	_, _ = b.buffer.Write(p[:keep])
	b.budget.remaining -= keep
	if keep < n {
		b.budget.exceeded = true
		b.budget.cancel()
	}
	return n, nil
}

func (c config) runValidator(ctx context.Context, path string, s selection) result {
	if s.format != "pdf" {
		if r, ok := inspectOfficeContainer(path, s); ok {
			return r
		}
	}
	bin := c.pdfBin
	args := []string{"validate", "--mode", s.mode, "--conf", "disable", "--offline", path}
	if s.format != "pdf" {
		bin = c.officeBin
		args = []string{path, s.office}
	}
	if c.sandbox != "" {
		timeout := s.timeout
		if timeout == 0 {
			timeout = c.validationTimeout
		}
		// .NET creates runtime scratch/mapping files larger than tiny input limits.
		// Keep upload size independent from this bounded per-file scratch allowance.
		scratchBytes := max(c.maxBytes, 64<<20)
		args = append([]string{strconv.Itoa(int(timeout.Seconds()) + 1), strconv.FormatInt(scratchBytes, 10), bin}, args...)
		bin = c.sandbox
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = filepath.Dir(path)
	// Never pass the bearer token, proxy credentials, or host environment to parsers.
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=" + cmd.Dir, "TMPDIR=" + cmd.Dir, "DOTNET_ROOT=/usr/share/dotnet", "DOTNET_EnableDiagnostics=0", "DOTNET_CLI_TELEMETRY_OPTOUT=1", "DOTNET_GCHeapHardLimit=0x10000000", "GOMEMLIMIT=256MiB", "GOMAXPROCS=2", "LANG=C.UTF-8"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = time.Second
	budget := &outputBudget{remaining: c.maxOutput, cancel: cancel}
	stdout, stderr := &outputBuffer{budget: budget}, &outputBuffer{budget: budget}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err := cmd.Run()
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	if budget.exceeded {
		return s.response("error", "validator output limit exceeded")
	}
	if ctx.Err() != nil {
		return s.response("error", "validation canceled or timed out")
	}
	// Upstream output can contain the temporary pathname. Do not expose host paths.
	out := strings.ReplaceAll(stdout.String(), cmd.Dir, "[upload]")
	diagnostic := strings.ReplaceAll(stderr.String(), cmd.Dir, "[upload]")
	code := 0
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return s.response("error", "validator could not start")
		}
		code = exit.ExitCode()
		if code < 0 || code == 125 || code == 126 || code == 127 {
			return s.response("error", fmt.Sprintf("validator crashed or sandbox failed (%s): %s", exit.ProcessState.String(), strings.TrimSpace(out+"\n"+diagnostic)))
		}
	}
	if s.format == "pdf" {
		return parsePDF(s, code, out, diagnostic)
	}
	return parseOffice(s, code, out, diagnostic)
}

func parsePDF(s selection, code int, stdout, stderr string) result {
	detail := strings.TrimSpace(stdout + "\n" + stderr)
	if code == 0 {
		// A zero exit without the completion marker must not silently become valid.
		for _, line := range strings.Split(detail, "\n") {
			if strings.TrimSpace(line) == "validation ok" {
				return s.response("valid", detail)
			}
		}
		return s.response("error", "pdfcpu did not report completed validation: "+detail)
	}
	if strings.Contains(detail, "Please provide the correct password") || strings.Contains(detail, "please provide the correct password") {
		return s.response("password_required", detail)
	}
	if strings.Contains(detail, "panic:") || strings.Contains(detail, "runtime:") || strings.Contains(detail, "unknown flag") || strings.Contains(detail, "Usage:") {
		return s.response("error", detail)
	}
	if detail == "" {
		return s.response("error", "pdfcpu failed without diagnostics")
	}
	return s.response("invalid", detail)
}

func parseOffice(s selection, code int, stdout, stderr string) result {
	if code != 0 {
		return s.response("error", "OOXML validator process failed: "+strings.TrimSpace(stderr))
	}
	var entries []struct {
		Description *string
		ErrorType   *string
		Path        json.RawMessage
		ID          *string
	}
	trimmed := strings.TrimSpace(stdout)
	if !strings.HasPrefix(trimmed, "[") || json.Unmarshal([]byte(trimmed), &entries) != nil {
		return s.response("error", "OOXML validator returned non-JSON or malformed output")
	}
	if len(entries) == 0 {
		return s.response("valid", "No OOXML validation errors for "+s.office)
	}
	for _, e := range entries {
		if e.Description == nil || e.ErrorType == nil || *e.ErrorType == "" {
			return s.response("error", "OOXML validator returned an unrecognized error record")
		}
	}
	return s.response("invalid", trimmed)
}

func inspectOfficeContainer(path string, s selection) (result, bool) {
	f, err := os.Open(path)
	if err != nil {
		return s.response("error", "could not read uploaded file"), true
	}
	defer f.Close()
	header := make([]byte, 512)
	n, _ := io.ReadFull(f, header)
	if n < 8 || !bytes.Equal(header[:8], []byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1}) {
		return result{}, false
	}
	// Standard encrypted OOXML stores these streams in the initial CFB directory
	// sector. Never infer encryption solely from the OLE signature (legacy Office).
	if n == 512 {
		shift := binary.LittleEndian.Uint16(header[30:32])
		sector := binary.LittleEndian.Uint32(header[48:52])
		if shift == 9 || shift == 12 {
			buf := make([]byte, 1<<shift)
			if _, err := f.ReadAt(buf, (int64(sector)+1)*int64(len(buf))); err == nil {
				names := map[string]bool{}
				for off := 0; off+128 <= len(buf); off += 128 {
					e := buf[off : off+128]
					length := int(binary.LittleEndian.Uint16(e[64:66]))
					if e[66] != 2 || length < 2 || length > 64 || length%2 != 0 {
						continue
					}
					var name strings.Builder
					for i := 0; i < length-2; i += 2 {
						name.WriteRune(rune(binary.LittleEndian.Uint16(e[i : i+2])))
					}
					names[name.String()] = true
				}
				if names["EncryptionInfo"] && names["EncryptedPackage"] {
					return s.response("password_required", "Encrypted OOXML package requires a password; decryption is not supported"), true
				}
			}
		}
	}
	return s.response("unsupported", "OLE compound file is not a supported unencrypted OOXML package"), true
}
