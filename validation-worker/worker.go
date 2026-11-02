package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type result struct {
	Status    string `json:"status"`
	Details   string `json:"details"`
	Validator string `json:"validator"`
	Version   string `json:"version"`
}

type selection struct {
	format, mode, office string
	timeout              time.Duration
}
type validateFunc func(context.Context, string, selection) result
type worker struct {
	cfg       config
	slots     chan struct{}
	validate  validateFunc
	tokenHash [32]byte
}

var officeVersions = map[string]bool{"Office2007": true, "Office2010": true, "Office2013": true, "Office2016": true, "Office2019": true, "Office2021": true, "Microsoft365": true}
var officeFormats = map[string]bool{"docx": true, "docm": true, "dotx": true, "dotm": true, "xlsx": true, "xlsm": true, "xltx": true, "xltm": true, "xlam": true, "pptx": true, "pptm": true, "potx": true, "potm": true, "ppam": true, "ppsm": true, "ppsx": true}

func newWorker(c config, validate validateFunc) *worker {
	if validate == nil {
		validate = c.runValidator
	}
	return &worker{c, make(chan struct{}, c.concurrency), validate, sha256.Sum256([]byte("Bearer " + c.token))}
}

func (s selection) response(status, details string) result {
	r := result{Status: status, Details: details, Validator: "validation-worker", Version: "1"}
	if s.format == "pdf" {
		r.Validator = "pdfcpu"
		r.Version = pdfVersion
	} else if officeFormats[s.format] {
		r.Validator = "OOXML-Validator"
		r.Version = officeVersion
	}
	return r
}

func parseSelection(q url.Values) (selection, error) {
	s := selection{format: q.Get("format"), mode: "strict", office: "Office2021"}
	for k, v := range q {
		if len(v) != 1 || (k != "format" && k != "pdf_mode" && k != "office_version" && k != "timeout_seconds") {
			return s, errors.New("unknown or repeated query parameter")
		}
	}
	if q.Has("timeout_seconds") {
		n, err := strconv.Atoi(q.Get("timeout_seconds"))
		if err != nil || n < 5 || n > 300 {
			return s, errors.New("timeout_seconds must be an integer from 5 to 300")
		}
		s.timeout = time.Duration(n) * time.Second
	}
	if s.format == "pdf" {
		if q.Has("office_version") {
			return s, errors.New("office_version is only allowed for Office documents")
		}
		if q.Has("pdf_mode") {
			s.mode = q.Get("pdf_mode")
		}
		if s.mode != "strict" && s.mode != "relaxed" {
			return s, errors.New("pdf_mode must be strict or relaxed")
		}
	} else if officeFormats[s.format] {
		if q.Has("pdf_mode") {
			return s, errors.New("pdf_mode is only allowed for PDF")
		}
		if q.Has("office_version") {
			s.office = q.Get("office_version")
		}
		if !officeVersions[s.office] {
			return s, errors.New("unsupported office_version")
		}
	} else {
		return s, errors.New("unsupported format")
	}
	return s, nil
}

func respond(w http.ResponseWriter, code int, r result) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(r)
}

func (a *worker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	empty := selection{}
	hash := sha256.Sum256([]byte(r.Header.Get("Authorization")))
	if len(r.Header.Values("Authorization")) != 1 || subtle.ConstantTimeCompare(hash[:], a.tokenHash[:]) != 1 {
		w.Header().Set("WWW-Authenticate", "Bearer")
		respond(w, 401, empty.response("error", "unauthorized"))
		return
	}
	if r.URL.Path == "/health" {
		a.health(w, r)
		return
	}
	if r.URL.Path != "/validate" {
		respond(w, 404, empty.response("error", "not found"))
		return
	}
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		respond(w, 405, empty.response("error", "POST required"))
		return
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		respond(w, 400, empty.response("unsupported", "malformed query"))
		return
	}
	s, err := parseSelection(q)
	if err != nil {
		respond(w, 400, s.response("unsupported", err.Error()))
		return
	}
	if enc := r.Header.Get("Content-Encoding"); enc != "" && enc != "identity" {
		respond(w, 415, s.response("unsupported", "compressed HTTP bodies are not supported"))
		return
	}
	if strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/") {
		respond(w, 415, s.response("unsupported", "send the raw file body, not multipart"))
		return
	}
	if r.ContentLength > a.cfg.maxBytes {
		respond(w, 413, s.response("error", "file exceeds upload limit"))
		return
	}
	select {
	case a.slots <- struct{}{}:
		defer func() { <-a.slots }()
	default:
		w.Header().Set("Retry-After", "1")
		respond(w, 429, s.response("error", "worker is busy"))
		return
	}
	if r.Context().Err() != nil {
		return
	}
	dir, err := os.MkdirTemp(a.cfg.tempDir, "validation-")
	if err != nil {
		respond(w, 500, s.response("error", "temporary storage unavailable"))
		return
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "input."+s.format)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		respond(w, 500, s.response("error", "temporary storage unavailable"))
		return
	}
	deadline := time.Now().Add(a.cfg.uploadTimeout)
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(deadline)
	ctx, cancel := context.WithDeadline(r.Context(), deadline)
	r.Body = http.MaxBytesReader(w, r.Body, a.cfg.maxBytes)
	body := r.Body
	finished := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { defer close(finished); _ = controller.SetReadDeadline(time.Now()); _ = body.Close() })
	n, copyErr := io.Copy(f, r.Body)
	closeErr := f.Close()
	if !stop() {
		<-finished
	}
	cancel()
	_ = controller.SetReadDeadline(time.Time{})
	if copyErr != nil {
		var maxErr *http.MaxBytesError
		var netErr net.Error
		switch {
		case errors.As(copyErr, &maxErr):
			respond(w, 413, s.response("error", "file exceeds upload limit"))
		case time.Now().After(deadline) || (errors.As(copyErr, &netErr) && netErr.Timeout()):
			respond(w, 408, s.response("error", "upload timed out"))
		default:
			respond(w, 400, s.response("error", "could not read upload"))
		}
		return
	}
	if closeErr != nil {
		respond(w, 500, s.response("error", "temporary storage write failed"))
		return
	}
	if n == 0 {
		respond(w, 400, s.response("invalid", "empty file"))
		return
	}
	if r.Context().Err() != nil {
		return
	}
	if err = os.Chmod(path, 0400); err != nil {
		respond(w, 500, s.response("error", "temporary storage unavailable"))
		return
	}
	if s.timeout == 0 {
		s.timeout = a.cfg.validationTimeout
	}
	ctx, cancel = context.WithTimeout(r.Context(), s.timeout)
	defer cancel()
	out := a.validate(ctx, path, s)
	code := http.StatusOK
	if ctx.Err() != nil {
		out = s.response("error", "validation canceled or timed out")
		code = 504
	} else if out.Status == "error" {
		code = 500
	}
	respond(w, code, out)
}

func executableReady(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode()&0111 != 0
}

func (a *worker) health(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		w.Header().Set("Allow", "GET")
		respond(w, 405, selection{}.response("error", "GET required"))
		return
	}
	type validatorHealth struct {
		Ready   bool   `json:"ready"`
		Version string `json:"version"`
	}
	pdf := validatorHealth{executableReady(a.cfg.pdfBin), pdfVersion}
	office := validatorHealth{executableReady(a.cfg.officeBin), officeVersion}
	sandbox := executableReady(a.cfg.sandbox)
	ready := pdf.Ready && office.Ready && sandbox
	status, code := "not_ready", 503
	if ready {
		status = "ready"
		code = 200
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(struct {
		Status       string                     `json:"status"`
		Ready        bool                       `json:"ready"`
		Validators   map[string]validatorHealth `json:"validators"`
		SandboxReady bool                       `json:"sandbox_ready"`
	}{status, ready, map[string]validatorHealth{"pdfcpu": pdf, "ooxml": office}, sandbox})
}
