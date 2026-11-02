package validation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var ErrRunning = errors.New("Проверка уже выполняется")

type Service struct {
	store     *Store
	validator Validator
	connect   func(context.Context, Config) (Remote, error)
	mu        sync.Mutex
	state     Status
	cancel    context.CancelFunc
	ctx       context.Context
	stop      context.CancelFunc
	wg        sync.WaitGroup
	tempDir   string
}

func NewService(parent context.Context, store *Store, validator Validator, tempDir string) (*Service, error) {
	if err := os.MkdirAll(tempDir, 0700); err != nil {
		return nil, err
	}
	// Only our temporary download files; database/key live outside this directory.
	entries, err := os.ReadDir(tempDir)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasPrefix(entry.Name(), "check-") {
			if err := os.Remove(filepath.Join(tempDir, entry.Name())); err != nil {
				return nil, err
			}
		}
	}
	ctx, stop := context.WithCancel(parent)
	s := &Service{store: store, validator: validator, connect: OpenRemote, ctx: ctx, stop: stop, tempDir: tempDir}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				c, err := s.store.Config()
				if err != nil || !c.AutoEnabled || c.Validate() != nil {
					continue
				}
				s.mu.Lock()
				due := !s.state.Running && (s.state.LastFinished == nil || time.Since(*s.state.LastFinished) >= time.Duration(c.IntervalSeconds)*time.Second)
				s.mu.Unlock()
				if due {
					_ = s.Scan()
				}
			}
		}
	}()
	return s, nil
}
func (s *Service) Close() { s.stop(); s.Cancel(); s.wg.Wait() }
func scope(c Config) string {
	b, _ := json.Marshal([]any{c.Host, c.Port, c.Username, c.Folders, c.Recursive})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
func policy(c Config) string {
	b, _ := json.Marshal([]any{c.PDFEnabled, c.PDFMode, c.OfficeEnabled, c.OfficeVersions, c.MaxFileMB})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
func resultID(scope, path string) string {
	sum := sha256.Sum256([]byte(scope + "\x00" + path))
	return hex.EncodeToString(sum[:])
}
func (s *Service) Config() (Config, error) { c, err := s.store.Config(); return c.Public(), err }
func (s *Service) Save(c Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Running {
		return ErrRunning
	}
	old, err := s.store.Config()
	if err != nil {
		return err
	}
	if c.Password == "" {
		c.Password = old.Password
	}
	if c.PrivateKey == "" {
		c.PrivateKey = old.PrivateKey
		if c.Passphrase == "" {
			c.Passphrase = old.Passphrase
		}
	}
	if err := c.Validate(); err != nil {
		return err
	}
	c.HasPassword = false
	c.HasPrivateKey = false
	c.HasPassphrase = false
	return s.store.SaveConfig(c)
}
func (s *Service) Results() ([]Result, error) {
	c, err := s.store.Config()
	if err != nil {
		return nil, err
	}
	return s.store.Results(scope(c))
}
func (s *Service) Status(ctx context.Context) (Status, error) {
	s.mu.Lock()
	state := s.state
	s.mu.Unlock()
	state.Counts = map[string]int{"valid": 0, "invalid": 0, "error": 0, "waiting": 0, "unsupported": 0, "password_required": 0, "skipped": 0}
	rows, err := s.Results()
	if err != nil {
		return state, err
	}
	for _, row := range rows {
		state.Counts[row.Status]++
	}
	if err := s.validator.Health(ctx); err != nil {
		state.WorkerError = err.Error()
	} else {
		state.WorkerAvailable = true
	}
	return state, nil
}
func (s *Service) Scan() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return fmt.Errorf("Сервер останавливается")
	}
	if s.state.Running {
		return ErrRunning
	}
	c, err := s.store.Config()
	if err != nil {
		return err
	}
	if err = c.Validate(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.cancel = cancel
	now := time.Now()
	s.state.Running = true
	s.state.LastStarted = &now
	s.state.LastError = ""
	s.state.Scanned = 0
	s.state.Checked = 0
	s.state.Queued = 0
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer cancel()
		err := s.scan(ctx, c)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.state.Running = false
		s.cancel = nil
		now := time.Now()
		s.state.LastFinished = &now
		if err != nil {
			s.state.LastError = err.Error()
		}
		s.state.Queued = 0
	}()
	return nil
}
func (s *Service) Cancel() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		s.cancel()
	}
}
func (s *Service) Retry(id string) error {
	s.mu.Lock()
	if s.state.Running {
		s.mu.Unlock()
		return ErrRunning
	}
	rows, err := s.Results()
	if err != nil {
		s.mu.Unlock()
		return err
	}
	found := false
	for _, r := range rows {
		if r.ID == id {
			r.Policy = ""
			err = s.store.PutResult(r)
			found = true
			break
		}
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("Файл не найден")
	}
	return s.Scan()
}
func (s *Service) Test(ctx context.Context) ([]FolderCheck, error) {
	c, err := s.store.Config()
	if err != nil {
		return nil, err
	}
	if err = c.Validate(); err != nil {
		return nil, err
	}
	return TestRemote(ctx, c)
}
func (s *Service) RecordSource(task, name, format string, sample bool) {
	status := "not_checked"
	if format == "pdf" && !sample {
		status = "generator_pdfcpu_strict"
	}
	if err := s.store.PutSource(Source{Name: name, TaskID: task, Format: format, Status: status, CreatedAt: time.Now()}); err != nil {
		s.mu.Lock()
		s.state.LastError = "Не удалось сохранить сопоставление с задачей генерации"
		s.mu.Unlock()
	}
}

func (s *Service) scan(ctx context.Context, c Config) error {
	if err := s.validator.Health(ctx); err != nil {
		return err
	}
	remote, err := s.connect(ctx, c)
	if err != nil {
		return fmt.Errorf("SSH: %w", err)
	}
	files, listErr := remote.List(ctx)
	remote.Close()
	if ctx.Err() != nil {
		return fmt.Errorf("Проверка отменена")
	}
	previous, err := s.store.Results(scope(c))
	if err != nil {
		return err
	}
	old := map[string]Result{}
	for _, row := range previous {
		old[row.ID] = row
	}
	todo := []RemoteFile{}
	for _, file := range files {
		r := Result{ID: resultID(scope(c), file.Path), Path: file.Path, Name: file.Name, Size: file.Size, MTime: file.MTime, Format: strings.ToLower(strings.TrimPrefix(path.Ext(file.Name), ".")), Status: "waiting", Checks: []Check{}, Scope: scope(c), Policy: policy(c)}
		if before, ok := old[r.ID]; ok && before.Size == r.Size && before.MTime.Equal(r.MTime) && before.Policy == r.Policy && before.Status != "error" && before.Status != "waiting" {
			continue
		}
		if source, err := s.store.Source(r.Name); err == nil {
			r.SourceTaskID = source.TaskID
			r.SourceStatus = source.Status
		}
		if !supported(r.Format) {
			r.Status = "unsupported"
			r.Checks = []Check{{Status: r.Status, Details: "Для этого формата нет валидатора"}}
		} else if r.Size > int64(c.MaxFileMB)*(1<<20) {
			r.Status = "skipped"
			r.Checks = []Check{{Status: r.Status, Details: "Размер превышает настроенный лимит"}}
		} else if (r.Format == "pdf" && !c.PDFEnabled) || (r.Format != "pdf" && !c.OfficeEnabled) {
			r.Status = "skipped"
			r.Checks = []Check{{Status: r.Status, Details: "Валидатор отключён в настройках"}}
		} else {
			todo = append(todo, file)
		}
		if err := s.store.PutResult(r); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.state.Scanned = len(files)
	s.state.Queued = len(todo)
	s.mu.Unlock()
	if len(todo) > 0 {
		// A second observation is required even for old files: mtime alone is not a completion signal.
		timer := time.NewTimer(time.Duration(c.SettleSeconds) * time.Second)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return fmt.Errorf("Проверка отменена")
		case <-timer.C:
		}
		jobs := make(chan RemoteFile)
		var wg sync.WaitGroup
		var saveMu sync.Mutex
		var saveErr error
		for i := 0; i < c.Workers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for file := range jobs {
					if ctx.Err() != nil {
						return
					}
					r := s.check(ctx, c, file)
					if err := s.store.PutResult(r); err != nil {
						saveMu.Lock()
						saveErr = err
						saveMu.Unlock()
					}
					s.mu.Lock()
					s.state.Queued--
					if r.Status != "waiting" {
						s.state.Checked++
					}
					s.mu.Unlock()
				}
			}()
		}
	loop:
		for _, file := range todo {
			select {
			case <-ctx.Done():
				break loop
			case jobs <- file:
			}
		}
		close(jobs)
		wg.Wait()
		if saveErr != nil {
			return fmt.Errorf("Не удалось сохранить результат: %w", saveErr)
		}
	}
	if ctx.Err() != nil {
		return fmt.Errorf("Проверка отменена")
	}
	if listErr != nil {
		return fmt.Errorf("Часть папок не прочитана: %w", listErr)
	}
	return nil
}
func supported(format string) bool {
	switch format {
	case "pdf", "docx", "docm", "dotm", "dotx", "pptx", "pptm", "potm", "potx", "ppam", "ppsm", "ppsx", "xlsx", "xlsm", "xltm", "xltx", "xlam":
		return true
	}
	return false
}

func (s *Service) check(parent context.Context, c Config, file RemoteFile) Result {
	ctx, cancel := context.WithTimeout(parent, time.Duration(c.TimeoutSeconds)*time.Second)
	defer cancel()
	now := time.Now()
	r := Result{ID: resultID(scope(c), file.Path), Path: file.Path, Name: file.Name, Format: strings.ToLower(strings.TrimPrefix(path.Ext(file.Name), ".")), Size: file.Size, MTime: file.MTime, Status: "error", CheckedAt: &now, Scope: scope(c), Policy: policy(c), Checks: []Check{}}
	if source, err := s.store.Source(file.Name); err == nil {
		r.SourceTaskID = source.TaskID
		r.SourceStatus = source.Status
	}
	fail := func(message string) Result { r.Checks = []Check{{Status: r.Status, Details: message}}; return r }
	remote, err := s.connect(ctx, c)
	if err != nil {
		return fail("Ошибка SSH: " + err.Error())
	}
	defer remote.Close()
	fileCopy, err := os.CreateTemp(s.tempDir, "check-*")
	if err != nil {
		return fail("Не удалось создать временную копию")
	}
	defer os.Remove(fileCopy.Name())
	defer fileCopy.Close()
	hash := sha256.New()
	err = remote.Download(ctx, file, io.MultiWriter(fileCopy, hash), int64(c.MaxFileMB)*(1<<20))
	if errors.Is(err, ErrFileChanged) {
		r.Status = "waiting"
		r.CheckedAt = nil
		return fail("Файл изменился: ожидаем завершения записи")
	}
	if err != nil {
		return fail("Не удалось скачать стабильную копию: " + err.Error())
	}
	if err := fileCopy.Close(); err != nil {
		return fail("Ошибка завершения записи временной копии")
	}
	r.SHA256 = hex.EncodeToString(hash.Sum(nil))
	profiles := c.OfficeVersions
	if r.Format == "pdf" {
		profiles = []string{c.PDFMode}
	}
	for _, profile := range profiles {
		if ctx.Err() != nil {
			r.Checks = append(r.Checks, Check{Status: "error", Profile: profile, Details: "Проверка отменена или превышен общий таймаут файла"})
			continue
		}
		r.Checks = append(r.Checks, s.validator.Check(ctx, fileCopy.Name(), r.Format, profile, c))
	}
	r.Status = aggregate(r.Checks)
	return r
}

func aggregate(checks []Check) string {
	if len(checks) == 0 {
		return "error"
	}
	rank := map[string]int{"valid": 0, "unsupported": 1, "invalid": 2, "password_required": 3, "error": 4}
	status := "valid"
	for _, c := range checks {
		if _, ok := rank[c.Status]; !ok {
			return "error"
		}
		if rank[c.Status] > rank[status] {
			status = c.Status
		}
	}
	return status
}
