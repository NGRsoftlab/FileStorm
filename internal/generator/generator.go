package generator

import (
	"bufio"
	"encoding/json"
	"file-generator/internal/models"
	"fmt"
	"log"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

type Generator struct {
	outputPath     string
	maxWorkers     int                               // максимальное число горутин
	passwordList   []string                          // список слабых паролей для динамического режима
	maliciousFiles map[string][]string               // тестовые образцы по формату
	tasks          map[string]*models.GenerationTask // явно указываем пакет
	cancelChans    map[string]chan struct{}          // каналы для отмены
	mu             sync.RWMutex
}

func (g *Generator) ensureOutputPath() error {
	outputPath := g.getOutputPath()

	if _, err := os.Stat(outputPath); os.IsNotExist(err) {
		if err := os.MkdirAll(outputPath, 0755); err != nil {
			return fmt.Errorf("failed to create output directory: %v", err)
		}
	} else if err != nil {
		return fmt.Errorf("error accessing output directory: %v", err)
	}
	return nil
}

func NewGenerator(outputPath string) *Generator {
	return &Generator{
		outputPath:     outputPath,
		maxWorkers:     100, // число горутин (вроде надо начать с 10)
		passwordList:   loadPasswordList("configs/passwords.txt"),
		maliciousFiles: loadMaliciousSamples(maliciousSamplesRoot),
		tasks:          make(map[string]*models.GenerationTask), // явно указываем пакет
		cancelChans:    make(map[string]chan struct{}),
	}
}

func (g *Generator) getOutputPath() string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.outputPath
}

func (g *Generator) SetOutputPath(outputPath string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.outputPath = outputPath
}

func (g *Generator) GenerateFile(filename string, sizeMB float64) error {
	if err := g.ensureOutputPath(); err != nil {
		return err
	}

	filePath := filepath.Join(g.getOutputPath(), filename)
	log.Printf("Attempting to create file: %s (size: %.3f MB)", filePath, sizeMB)

	// Уникальный seed для каждого файла
	seed := time.Now().UnixNano() ^ int64(len(filename))
	rng := rand.New(rand.NewSource(seed))

	file, err := os.Create(filePath)
	if err != nil {
		log.Printf("Failed to create file: %v", err)
		return err
	}
	defer file.Close()

	sizeBytes := sizeMBToBytes(sizeMB)
	buffer := make([]byte, 4*1024*1024) // 4 MB buffer

	for written := int64(0); written < sizeBytes; {
		// Заполняем буфер псевдослучайными данными
		for i := range buffer {
			buffer[i] = byte(rng.Intn(256))
		}

		toWrite := len(buffer)
		if written+int64(toWrite) > sizeBytes {
			toWrite = int(sizeBytes - written)
		}

		_, err = file.Write(buffer[:toWrite])
		if err != nil {
			log.Printf("Failed to write to file: %v", err)
			return err
		}

		written += int64(toWrite)
		if written%(100*1024*1024) == 0 {
			log.Printf("Written %d bytes so far", written)
		}
	}

	log.Printf("Successfully wrote %d bytes to %s", sizeBytes, filePath)
	return nil
}

func (g *Generator) ListFiles() ([]FileInfo, error) {
	files := make([]FileInfo, 0)
	outputPath := g.getOutputPath()
	entries, err := os.ReadDir(outputPath)
	if err != nil {
		return nil, err
	}

	for _, entry := range entries {
		if !entry.IsDir() {
			info, err := entry.Info()
			if err != nil {
				continue
			}
			files = append(files, FileInfo{
				Filename:  entry.Name(),
				SizeMB:    bytesToSizeMB(info.Size()),
				CreatedAt: info.ModTime(),
				Path:      filepath.Join(outputPath, entry.Name()),
			})
		}
	}
	return files, nil
}

type FileInfo struct {
	Filename  string    `json:"filename"`
	SizeMB    float64   `json:"size_mb"`
	CreatedAt time.Time `json:"created_at"`
	Path      string    `json:"path"`
}

func (g *Generator) DeleteFile(filename string) error {
	if filename != filepath.Base(filename) {
		return fmt.Errorf("invalid filename")
	}
	filePath := filepath.Join(g.getOutputPath(), filename)
	return os.Remove(filePath)
}

func (g *Generator) GenerateTextFile(filename string, sizeMB float64) error {
	if err := g.ensureOutputPath(); err != nil {
		return err
	}

	filePath := filepath.Join(g.getOutputPath(), filename)
	log.Printf("Attempting to create text file: %s (size: %.3f MB)", filePath, sizeMB)

	file, err := os.Create(filePath)
	if err != nil {
		return err
	}
	defer file.Close()

	writer := bufio.NewWriterSize(file, 4*1024*1024)
	defer writer.Flush()

	sizeBytes := sizeMBToBytes(sizeMB)
	words := []string{"hello", "world", "test", "file", "generator", "api", "server", "go", "programming"}

	var sb strings.Builder
	sb.Grow(1024) // резервируем место для 1 КБ данных

	written := int64(0)
	for written < sizeBytes {
		sb.Reset()

		// Строим строку без fmt.Sprintf
		word := words[rand.Intn(len(words))]
		sb.WriteString(word)
		sb.WriteByte(' ')
		sb.WriteString(fmt.Sprint(rand.Intn(1000)))
		sb.WriteByte('\n')

		line := sb.String()
		n, err := writer.WriteString(line)
		if err != nil {
			return err
		}
		written += int64(n)
	}

	log.Printf("Successfully wrote %d bytes to text file %s", written, filePath)
	return nil
}

func (g *Generator) GenerateJSONFile(filename string, sizeMB float64) error {
	if err := g.ensureOutputPath(); err != nil {
		return err
	}

	filePath := filepath.Join(g.getOutputPath(), filename)
	log.Printf("Attempting to create JSON file: %s (size: %.3f MB)", filePath, sizeMB)

	file, err := os.Create(filePath)
	if err != nil {
		return err
	}
	defer file.Close()

	sizeBytes := sizeMBToBytes(sizeMB)
	written := int64(0)

	for written < sizeBytes {
		data := map[string]interface{}{
			"id":        rand.Intn(1000),
			"name":      fmt.Sprintf("item_%d", rand.Intn(100)),
			"value":     rand.Float64(),
			"timestamp": time.Now().Format(time.RFC3339),
		}

		jsonData, err := json.Marshal(data)
		if err != nil {
			return err
		}

		_, err = file.Write(jsonData)
		if err != nil {
			return err
		}
		written += int64(len(jsonData))
		file.WriteString("\n")
		written++
	}

	log.Printf("Successfully wrote %d bytes to JSON file %s", written, filePath)
	return nil
}

func (g *Generator) GenerateBatchFiles(req models.BatchGenerateRequest) (string, error) {
	taskID := fmt.Sprintf("task_%d", time.Now().UnixNano())
	cancelChan := make(chan struct{})
	totalMinutes := req.EffectiveDurationMinutes()
	totalFiles := req.TotalFiles()
	mode := req.EffectiveMode()
	fileTypes := req.EffectiveFileTypes()
	if mode == models.ModeMalicious {
		fileTypes = req.EffectiveMaliciousTypes()
	}
	minSizeMB, maxSizeMB := req.EffectiveSizeRange()

	task := &models.GenerationTask{
		ID:              taskID,
		StartTime:       time.Now(),
		Status:          "running",
		Generated:       0,
		Total:           totalFiles,
		SizeMB:          maxSizeMB,
		MinSizeMB:       minSizeMB,
		MaxSizeMB:       maxSizeMB,
		DurationMinutes: totalMinutes,
		Mode:            mode,
		FileTypes:       fileTypes,
		MaliciousTypes:  req.MaliciousTypes,
		ArchiveDepth:    req.ArchiveDepth,
	}

	g.mu.Lock()
	g.tasks[taskID] = task
	g.cancelChans[taskID] = cancelChan
	g.mu.Unlock()

	go func() {
		defer func() {
			g.mu.Lock()
			delete(g.cancelChans, taskID)
			g.mu.Unlock()
		}()

		taskCh := make(chan int, g.maxWorkers*2)
		var workerWg sync.WaitGroup
		var generated int32
		var taskFileCounter int64

		updateProgress := func(value int32) {
			g.mu.Lock()
			task.Generated = int(value)
			g.mu.Unlock()
		}

		for w := 0; w < g.maxWorkers; w++ {
			workerWg.Add(1)
			go func(workerID int) {
				defer workerWg.Done()
				rng := rand.New(rand.NewSource(time.Now().UnixNano() ^ int64(workerID)))
				for range taskCh {
					select {
					case <-cancelChan:
						return
					default:
						fileType := chooseFileType(fileTypes, rng)
						sizeMB := chooseSizeMB(minSizeMB, maxSizeMB, rng)
						fileNumber := atomic.AddInt64(&taskFileCounter, 1)
						if mode == models.ModeMalicious {
							_, err := g.generateMaliciousFile(fileType, fileNumber, rng)
							if err == nil {
								updateProgress(atomic.AddInt32(&generated, 1))
							} else {
								log.Printf("[ERROR] Failed to generate malicious %s file: %v", fileType, err)
							}
							continue
						}
						archivePassword := ""
						if fileType == "zip_password" {
							archivePassword = g.resolveArchivePassword(req.ArchivePassword, req.ArchivePasswordMode, fileNumber, rng)
						}
						filename := generateFilename(fileType, fileNumber, archivePassword, req.ArchivePasswordMode)
						err := g.generateByType(filename, fileType, sizeMB, req.ArchiveDepth, archivePassword)
						if err == nil {
							updateProgress(atomic.AddInt32(&generated, 1))
						} else {
							log.Printf("[ERROR] Failed to generate %s file: %v", fileType, err)
						}
					}
				}
			}(w)
		}

		interval := time.Minute / time.Duration(req.RatePerMinute)
		if interval <= 0 {
			interval = time.Nanosecond
		}
		schedulerRNG := rand.New(rand.NewSource(time.Now().UnixNano() ^ int64(totalFiles)))

		for i := 0; i < totalFiles; i++ {
			delay := nextScheduleDelay(mode, interval, schedulerRNG)
			timer := time.NewTimer(delay)
			select {
			case <-cancelChan:
				timer.Stop()
				g.mu.Lock()
				task.Status = "cancelled"
				g.mu.Unlock()
				close(taskCh)
				workerWg.Wait()
				return
			case <-timer.C:
				taskCh <- i
				if i%100 == 0 { // Логируем прогресс каждые 100 файлов
					log.Printf("[PROGRESS] Task %s: %d/%d files scheduled", taskID, i, totalFiles)
				}
			}
		}

		close(taskCh)
		workerWg.Wait()

		g.mu.Lock()
		task.Generated = int(generated)
		task.Status = "completed"
		g.mu.Unlock()

		log.Printf("[SUCCESS] Task %s completed: %d/%d files generated", taskID, task.Generated, totalFiles)
	}()

	return taskID, nil
}

func (g *Generator) HasMaliciousSamples(format string) bool {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return len(g.maliciousFiles[format]) > 0
}

func chooseFileType(fileTypes []string, rng *rand.Rand) string {
	if len(fileTypes) == 0 {
		return "binary"
	}
	return fileTypes[rng.Intn(len(fileTypes))]
}

func chooseSizeMB(minSizeMB, maxSizeMB float64, rng *rand.Rand) float64 {
	if maxSizeMB <= minSizeMB {
		return minSizeMB
	}
	sizeMB := minSizeMB + rng.Float64()*(maxSizeMB-minSizeMB)
	return math.Round(sizeMB*1000) / 1000
}

func loadPasswordList(path string) []string {
	file, err := os.Open(path)
	if err != nil {
		log.Printf("[WARN] Failed to load password list %s: %v", path, err)
		return []string{defaultArchivePassword}
	}
	defer file.Close()

	passwords := make([]string, 0, 1024)
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		password := strings.TrimSpace(scanner.Text())
		if password == "" {
			continue
		}
		passwords = append(passwords, password)
	}
	if err := scanner.Err(); err != nil {
		log.Printf("[WARN] Failed to read password list %s: %v", path, err)
	}
	if len(passwords) == 0 {
		return []string{defaultArchivePassword}
	}
	return passwords
}

func sizeMBToBytes(sizeMB float64) int64 {
	if sizeMB <= 0 {
		return 0
	}

	sizeBytes := int64(math.Round(sizeMB * 1024 * 1024))
	if sizeBytes < 1 {
		return 1
	}
	return sizeBytes
}

func bytesToSizeMB(sizeBytes int64) float64 {
	sizeMB := float64(sizeBytes) / (1024 * 1024)
	return math.Round(sizeMB*1000) / 1000
}

func nextScheduleDelay(mode string, baseInterval time.Duration, rng *rand.Rand) time.Duration {
	if mode != models.ModeBursty {
		return baseInterval
	}

	maxDelay := int64(baseInterval * 2)
	if maxDelay <= 0 {
		return time.Nanosecond
	}
	return time.Duration(rng.Int63n(maxDelay + 1))
}

func (g *Generator) generateByType(filename, fileType string, sizeMB float64, archiveDepth int, archivePassword string) error {
	switch fileType {
	case "text":
		return g.GenerateTextFile(filename, sizeMB)
	case "json":
		return g.GenerateJSONFile(filename, sizeMB)
	case "pdf":
		return g.GeneratePDFFile(filename, sizeMB)
	case "exe":
		return g.GenerateExecutableFile(filename, sizeMB)
	case "zip":
		return g.GenerateArchiveFile(filename, sizeMB, archiveDepth, "")
	case "zip_password":
		return g.GenerateArchiveFile(filename, sizeMB, archiveDepth, archivePassword)
	case "binary":
		fallthrough
	default:
		return g.GenerateFile(filename, sizeMB)
	}
}

func (g *Generator) resolveArchivePassword(staticPassword, mode string, fileNumber int64, rng *rand.Rand) string {
	if mode != models.ArchivePasswordModeDynamic {
		return staticPassword
	}
	return g.randomPasswordFromList(rng)
}

func (g *Generator) randomPasswordFromList(rng *rand.Rand) string {
	if len(g.passwordList) == 0 {
		return defaultArchivePassword
	}
	return g.passwordList[rng.Intn(len(g.passwordList))]
}

func (g *Generator) GeneratePDFFile(filename string, sizeMB float64) error {
	if err := g.ensureOutputPath(); err != nil {
		return err
	}

	filePath := filepath.Join(g.getOutputPath(), filename)
	file, err := os.Create(filePath)
	if err != nil {
		return err
	}
	prefix, suffix, payloadSize := validPDFLayout(sizeMBToBytes(sizeMB))
	if _, err := file.Write(prefix); err != nil {
		file.Close()
		return err
	}
	if err := writePDFPayload(file, payloadSize); err != nil {
		file.Close()
		return err
	}
	if _, err := file.Write(suffix); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}

	if err := api.ValidateFile(filePath, model.NewDefaultConfiguration()); err != nil {
		_ = os.Remove(filePath)
		return fmt.Errorf("generated PDF failed pdfcpu validation: %w", err)
	}
	return nil
}

// CancelGeneration отменяет задачу по ID
func (g *Generator) CancelGeneration(taskID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	cancelChan, exists := g.cancelChans[taskID]
	if !exists {
		return fmt.Errorf("task %s not found", taskID)
	}

	close(cancelChan)
	delete(g.cancelChans, taskID)
	return nil
}

// GetTaskStatus возвращает статус задачи
func (g *Generator) GetTaskStatus(taskID string) (*models.GenerationTask, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	task, exists := g.tasks[taskID]
	if !exists {
		return nil, fmt.Errorf("task %s not found", taskID)
	}
	taskCopy := *task
	return &taskCopy, nil
}

// Вспомогательный метод для генерации имени файла с учётом типа и порядкового номера
func generateFilename(fileType string, counter int64, archivePassword string, archivePasswordMode string) string {
	ext := "bin"
	switch fileType {
	case "text":
		ext = "txt"
	case "json":
		ext = "json"
	case "pdf":
		ext = "pdf"
	case "exe":
		ext = "exe"
	case "zip", "zip_password":
		ext = "zip"
	}

	// Получаем наносекундную временную метку
	timestamp := time.Now().UnixNano()
	passwordPart := ""
	if fileType == "zip_password" && archivePasswordMode == models.ArchivePasswordModeDynamic {
		passwordPart = "_" + sanitizeFilenamePart(archivePassword)
	}

	// Форматируем имя: наносекунда + порядковый номер (6 цифр с ведущими нулями)
	return fmt.Sprintf("file_%d%s_%06d.%s", timestamp, passwordPart, counter, ext)
}

func sanitizeFilenamePart(value string) string {
	if value == "" {
		return "password"
	}

	var builder strings.Builder
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			builder.WriteRune(r)
			continue
		}
		builder.WriteByte('_')
	}

	sanitized := strings.Trim(builder.String(), "_")
	if sanitized == "" {
		return "password"
	}
	if len(sanitized) > 64 {
		return sanitized[:64]
	}
	return sanitized
}
