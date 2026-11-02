package validation

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

type Validator interface {
	Check(context.Context, string, string, string, Config) Check
	Health(context.Context) error
}

type Worker struct {
	URL, Token string
	Client     *http.Client
}

func NewWorker(address, token string) *Worker {
	return &Worker{URL: strings.TrimRight(address, "/"), Token: token, Client: &http.Client{Timeout: 310 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (w *Worker) Health(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", w.URL+"/health", nil)
	if err != nil {
		return fmt.Errorf("Некорректный адрес валидатора")
	}
	req.Header.Set("Authorization", "Bearer "+w.Token)
	resp, err := w.Client.Do(req)
	if err != nil {
		return fmt.Errorf("Контейнер валидаторов недоступен")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Контейнер валидаторов не готов (HTTP %d)", resp.StatusCode)
	}
	return nil
}
func (w *Worker) Check(ctx context.Context, filename, format, profile string, c Config) Check {
	check := Check{Status: "error", Profile: profile, Validator: "OOXML-Validator"}
	if format == "pdf" {
		check.Validator = "pdfcpu"
	}
	f, err := os.Open(filename)
	if err != nil {
		check.Details = "Не удалось открыть временную копию"
		return check
	}
	defer f.Close()
	query := url.Values{"format": {format}, "timeout_seconds": {fmt.Sprint(c.TimeoutSeconds)}}
	if format == "pdf" {
		query.Set("pdf_mode", c.PDFMode)
	} else {
		query.Set("office_version", profile)
	}
	req, err := http.NewRequestWithContext(ctx, "POST", w.URL+"/validate?"+query.Encode(), f)
	if err != nil {
		check.Details = "Некорректный адрес валидатора"
		return check
	}
	req.Header.Set("Authorization", "Bearer "+w.Token)
	req.Header.Set("Content-Type", "application/octet-stream")
	if stat, err := f.Stat(); err == nil {
		req.ContentLength = stat.Size()
	}
	resp, err := w.Client.Do(req)
	if err != nil {
		check.Details = "Валидатор недоступен, проверка отменена или превышен таймаут"
		return check
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		check.Details = fmt.Sprintf("Валидатор вернул HTTP %d", resp.StatusCode)
		return check
	}
	// The worker bounds CLI output at 1 MiB; JSON escaping may expand it sixfold.
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&check); err != nil {
		check.Status = "error"
		check.Details = "Некорректный ответ валидатора"
	}
	switch check.Status {
	case "valid", "invalid", "unsupported", "password_required", "error":
	default:
		check.Status = "error"
		check.Details = "Неизвестный результат валидатора"
	}
	check.Profile = profile
	if len(check.Details) > 32768 {
		check.Details = check.Details[:32768]
	}
	return check
}
