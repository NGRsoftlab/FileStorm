package generator

import (
	"encoding/json"
	"file-generator/internal/models"
	"fmt"
	"log"
	"math/rand"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	_ "sync/atomic" // добавлен импорт
	"time"
)

type Generator struct {
	outputPath  string
	fileCounter int64
	tasks       map[string]*models.GenerationTask // явно указываем пакет
	cancelChans map[string]chan struct{}          // каналы для отмены
	mu          sync.RWMutex
}

func NewGenerator(outputPath string) *Generator {
	return &Generator{
		outputPath:  outputPath,
		fileCounter: 0,
		tasks:       make(map[string]*models.GenerationTask), // явно указываем пакет
		cancelChans: make(map[string]chan struct{}),
	}
}

func (g *Generator) GenerateFile(filename string, sizeMB int) error {
	filePath := filepath.Join(g.outputPath, filename)
	log.Printf("Attempting to create file: %s (size: %d MB)", filePath, sizeMB)

	file, err := os.Create(filePath)
	if err != nil {
		log.Printf("Failed to create file: %v", err)
		return err
	}
	defer func() {
		if err := file.Close(); err != nil {
			log.Printf("Error closing file: %v", err)
		}
	}()

	sizeBytes := int64(sizeMB) * 1024 * 1024
	buffer := make([]byte, 64*1024) // 64 KB buffer

	for written := int64(0); written < sizeBytes; {
		n, err := rand.Read(buffer)
		if err != nil {
			log.Printf("Failed to read random data: %v", err)
			return err
		}

		toWrite := n
		if written+int64(toWrite) > sizeBytes {
			toWrite = int(sizeBytes - written)
		}

		_, err = file.Write(buffer[:toWrite])
		if err != nil {
			log.Printf("Failed to write to file: %v", err)
			return err
		}

		written += int64(toWrite)
		log.Printf("Written %d bytes so far", written)
	}

	log.Printf("Successfully wrote %d bytes to %s", sizeBytes, filePath)
	return nil
}

func (g *Generator) ListFiles() ([]FileInfo, error) {
	var files []FileInfo
	entries, err := os.ReadDir(g.outputPath)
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
				SizeMB:    int(info.Size() / (1024 * 1024)),
				CreatedAt: info.ModTime(),
				Path:      filepath.Join(g.outputPath, entry.Name()),
			})
		}
	}
	return files, nil
}

type FileInfo struct {
	Filename  string    `json:"filename"`
	SizeMB    int       `json:"size_mb"`
	CreatedAt time.Time `json:"created_at"`
	Path      string    `json:"path"`
}

func (g *Generator) DeleteFile(filename string) error {
	filePath := filepath.Join(g.outputPath, filename)
	return os.Remove(filePath)
}

func (g *Generator) GenerateTextFile(filename string, sizeMB int) error {
	filePath := filepath.Join(g.outputPath, filename)
	log.Printf("Attempting to create text file: %s (size: %d MB)", filePath, sizeMB)

	file, err := os.Create(filePath)
	if err != nil {
		return err
	}
	defer file.Close()

	sizeBytes := int64(sizeMB) * 1024 * 1024
	words := []string{"hello", "world", "test", "file", "generator", "api", "server", "go", "programming"}

	written := int64(0)
	for written < sizeBytes {
		word := words[rand.Intn(len(words))]
		line := fmt.Sprintf("%s %d\n", word, rand.Intn(1000))

		n, err := file.WriteString(line)
		if err != nil {
			return err
		}
		written += int64(n)
	}

	log.Printf("Successfully wrote %d bytes to text file %s", written, filePath)
	return nil
}

func (g *Generator) GenerateJSONFile(filename string, sizeMB int) error {
	filePath := filepath.Join(g.outputPath, filename)
	log.Printf("Attempting to create JSON file: %s (size: %d MB)", filePath, sizeMB)

	file, err := os.Create(filePath)
	if err != nil {
		return err
	}
	defer file.Close()

	sizeBytes := int64(sizeMB) * 1024 * 1024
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

	totalMinutes := req.DurationHours * 60
	totalFiles := req.RatePerMinute * totalMinutes

	task := &models.GenerationTask{
		ID:            taskID,
		StartTime:     time.Now(),
		Status:        "running",
		Generated:     0,
		Total:         totalFiles,
		SizeMB:        req.SizeMB,
		DurationHours: req.DurationHours,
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

		interval := time.Duration(60000/req.RatePerMinute) * time.Millisecond
		for i := 0; i < totalFiles; i++ {
			select {
			case <-cancelChan:
				g.mu.Lock()
				task.Status = "cancelled"
				g.mu.Unlock()
				log.Printf("[INFO] Task %s cancelled at file %d/%d", taskID, i, totalFiles)
				return
			default:
				// Генерация файла
				filename := g.generateFilename(req.FileType)
				var err error
				switch req.FileType {
				case "text":
					err = g.GenerateTextFile(filename, req.SizeMB)
				case "json":
					err = g.GenerateJSONFile(filename, req.SizeMB)
				default:
					err = g.GenerateFile(filename, req.SizeMB)
				}
				if err != nil {
					log.Printf("[ERROR] Failed to generate file %s: %v", filename, err)
				} else {
					g.mu.Lock()
					task.Generated++
					g.mu.Unlock()
				}
				log.Printf("[SUCCESS] Generated file %d/%d: %s", i+1, totalFiles, filename)

				// Ждём перед следующей генерацией (если не последний файл)
				if i < totalFiles-1 {
					time.Sleep(interval)
				}
			}
		}

		g.mu.Lock()
		task.Status = "completed"
		g.mu.Unlock()
		log.Printf("[SUCCESS] Task %s completed: %d/%d files generated", taskID, task.Generated, task.Total)
	}()

	return taskID, nil
}

// CancelGeneration отменяет задачу по ID
func (g *Generator) CancelGeneration(taskID string) error {
	g.mu.RLock()
	cancelChan, exists := g.cancelChans[taskID]
	g.mu.RUnlock()

	if !exists {
		return fmt.Errorf("task %s not found", taskID)
	}

	close(cancelChan)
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
	return task, nil
}

// Вспомогательный метод для генерации имени файла с учётом типа и порядкового номера
func (g *Generator) generateFilename(fileType string) string {
	ext := "bin"
	switch fileType {
	case "text":
		ext = "txt"
	case "json":
		ext = "json"
	}

	// Получаем наносекундную временную метку
	timestamp := time.Now().UnixNano()

	// Атомарно увеличиваем счётчик и получаем порядковый номер
	counter := atomic.AddInt64(&g.fileCounter, 1)

	// Форматируем имя: наносекунда + порядковый номер (6 цифр с ведущими нулями)
	return fmt.Sprintf("file_%d_%06d.%s", timestamp, counter, ext)
}
