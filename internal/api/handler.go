package api

// @title File Generator API
// @version 1.0.0
// @description API для управления генерацией файлов
// @termsOfService http://swagger.io/terms/

// @contact.name API Support
// @contact.url http://www.swagger.io/support
// @contact.email support@example.com

// @license.name Apache 2.0
// @license.url http://www.apache.org/licenses/LICENSE-2.0.html

// @host localhost:8080
// @BasePath /api/v1
// @schemes http

import (
	"bytes"
	"encoding/json"
	"file-generator/internal/config"
	"file-generator/internal/generator"
	"file-generator/internal/models"
	"file-generator/internal/service"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/gorilla/mux"
)

type Handler struct {
	fileService   *service.FileService
	configService *config.ConfigService // заменяем cfg на configService
	generator     *generator.Generator
}

// NewHandler теперь принимает ConfigService вместо Config
func NewHandler(configService *config.ConfigService) *Handler {
	h := &Handler{
		fileService:   service.NewFileService(configService),
		configService: configService,
		generator:     generator.NewGenerator(configService.GetOutputPath()),
	}
	return h
}

func (h *Handler) GenerateHandler(w http.ResponseWriter, r *http.Request) {
	log.Printf("[DEBUG] GenerateHandler called, method: %s", r.Method)

	if r.Method != http.MethodPost {
		log.Println("[ERROR] Method not allowed")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	sizeStr := r.URL.Query().Get("size")
	log.Printf("[DEBUG] Size parameter: %s", sizeStr)

	sizeMB, err := strconv.Atoi(sizeStr)
	if err != nil {
		log.Printf("[ERROR] Invalid size: %v", err)
		http.Error(w, "Invalid size", http.StatusBadRequest)
		return
	}
	log.Printf("[DEBUG] Generating file with size: %d MB", sizeMB)

	// Проверка диапазона размеров — используем configService
	minSize := h.configService.Cfg.Generator.MinSizeMB
	maxSize := h.configService.Cfg.Generator.MaxSizeMB

	if sizeMB < minSize || sizeMB > maxSize {
		log.Printf("[ERROR] Size %d MB out of range [%d-%d]",
			sizeMB, minSize, maxSize)
		http.Error(w, "Size out of range", http.StatusBadRequest)
		return
	}

	// Получаем тип файла из запроса
	fileType := r.URL.Query().Get("type")
	log.Printf("[DEBUG] File type requested: %s", fileType)

	var filename string

	switch fileType {
	case "text":
		filename = fmt.Sprintf("file_%d.txt", time.Now().UnixNano())
		log.Printf("[DEBUG] Creating text file: %s", filename)
		err = h.generator.GenerateTextFile(filename, sizeMB)
	case "json":
		filename = fmt.Sprintf("file_%d.json", time.Now().UnixNano())
		log.Printf("[DEBUG] Creating JSON file: %s", filename)
		err = h.generator.GenerateJSONFile(filename, sizeMB)
	default:
		filename = fmt.Sprintf("file_%d.bin", time.Now().UnixNano())
		log.Printf("[DEBUG] Creating binary file: %s", filename)
		err = h.generator.GenerateFile(filename, sizeMB) // бинарный по умолчанию
	}

	if err != nil {
		log.Printf("[ERROR] Failed to generate %s file: %v", fileType, err)
		http.Error(w, "Failed to generate file", http.StatusInternalServerError)
		return
	}

	log.Printf("[SUCCESS] %s file generated: %s", fileType, filename)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"filename": filename})
}

// StatusHandler Status godoc
// @Summary Проверка статуса сервера
// @Description Возвращает статус работы сервера
// @Tags System
// @Produce text/plain
// @Success 200 {string} string "Server is running"
// @Router /api/v1/status [get]
func (h *Handler) StatusHandler(w http.ResponseWriter, r *http.Request) {
	log.Println("[DEBUG] StatusHandler called")
	w.Write([]byte("Server is running"))
}

func (h *Handler) ListFilesHandler(w http.ResponseWriter, r *http.Request) {
	files, err := h.generator.ListFiles()
	if err != nil {
		log.Printf("[ERROR] Failed to list files: %v", err)
		http.Error(w, "Failed to list files", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(files)
}

func (h *Handler) DeleteFileHandler(w http.ResponseWriter, r *http.Request) {
	filename := r.URL.Path[len("/api/v1/files/"):]
	err := h.generator.DeleteFile(filename)
	if err != nil {
		log.Printf("[ERROR] Failed to delete file %s: %v", filename, err)
		http.Error(w, "Failed to delete file", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// BatchGenerateHandler BatchGenerate godoc
// @Summary Запуск пакетной генерации файлов
// @Description Инициирует процесс генерации файлов с заданными параметрами
// @Tags Generation
// @Accept json
// @Produce json
// @Param request body models.BatchGenerateRequest true "Параметры генерации"
// @Success 200 {object} models.BatchGenerateResponse "Успешный запуск генерации"
// @Failure 400 {string} string "Ошибка валидации параметров"
// @Failure 500 {string} string "Внутренняя ошибка сервера"
// @Router /api/v1/batch-generate [post]
func (h *Handler) BatchGenerateHandler(w http.ResponseWriter, r *http.Request) {
	var req models.BatchGenerateRequest
	body, _ := io.ReadAll(r.Body)
	log.Printf("[DEBUG] Raw request body: %s", string(body))

	err := json.NewDecoder(bytes.NewReader(body)).Decode(&req)
	if err != nil {
		log.Printf("[ERROR] Failed to parse request JSON: %v", err)
		http.Error(w, "Invalid request format", http.StatusBadRequest)
		return
	}
	// Валидация параметров — используем configService
	minSize := h.configService.Cfg.Generator.MinSizeMB
	maxSize := h.configService.Cfg.Generator.MaxSizeMB

	if req.SizeMB < minSize || req.SizeMB > maxSize {
		http.Error(w, fmt.Sprintf("Size must be between %d and %d MB",
			minSize, maxSize), http.StatusBadRequest)
		return
	}
	if req.DurationHours <= 0 {
		http.Error(w, "Duration must be positive", http.StatusBadRequest)
		return
	}
	if req.RatePerMinute <= 0 {
		http.Error(w, "Rate must be positive", http.StatusBadRequest)
		return
	}

	log.Printf("[INFO] Starting batch generation: %d MB each, over %d hours at %d/min",
		req.SizeMB, req.DurationHours, req.RatePerMinute)

	taskID, err := h.generator.GenerateBatchFiles(req) // теперь получаем ID задачи
	if err != nil {
		log.Printf("[ERROR] Batch generation failed: %v", err)
		http.Error(w, "Batch generation failed", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(models.BatchGenerateResponse{
		Message: "Batch generation started",
		TaskID:  taskID,
		Count:   req.RatePerMinute * req.DurationHours * 60, // рассчитываем общее количество
	})
}

// CancelGenerationHandler CancelGeneration godoc
// @Summary Отмена генерации
// @Description Прерывает выполнение пакетной генерации по ID задачи
// @Tags Generation
// @Produce json
// @Param task_id path string true "ID задачи генерации"
// @Success 200 {object} map[string]string "Задача отменена"
// @Failure 404 {string} string "Задача не найдена"
// @Router /api/v1/batch-generate/{task_id}/cancel [post]
func (h *Handler) CancelGenerationHandler(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	taskID := vars["task_id"]

	err := h.generator.CancelGeneration(taskID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"message": "Generation cancelled",
		"task_id": taskID,
	})
}

// GetGenerationStatusHandler GetGenerationStatus godoc
// @Summary Статус генерации
// @Description Возвращает текущий статус пакетной генерации
// @Tags Generation
// @Produce json
// @Param task_id path string true "ID задачи генерации"
// @Success 200 {object} models.GenerationTask "Статус задачи"
// @Failure 404 {string} string "Задача не найдена"
// @Router /api/v1/batch-generate/{task_id}/status [get]
func (h *Handler) GetGenerationStatusHandler(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	taskID := vars["task_id"]

	task, err := h.generator.GetTaskStatus(taskID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(task)
}

// GetOutputPathHandler returns current output path
// GetOutputPath godoc
// @Summary Получить текущий путь для генерации файлов
// @Description Возвращает текущий путь, куда сохраняются сгенерированные файлы
// @Tags File Management
// @Produce json
// @Success 200 {object} models.FileConfig "Текущий путь"
// @Failure 500 {string} string "Ошибка сервера"
// @Router /api/v1/file-config/output-path [get]
func (h *Handler) GetOutputPathHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	response := models.FileConfig{
		OutputPath: h.fileService.GetOutputPath(),
	}

	json.NewEncoder(w).Encode(response)
}

// SetOutputPathHandler sets new output path
// SetOutputPath godoc
// @Summary Установить новый путь для генерации файлов
// @Description Устанавливает новый путь для сохранения файлов и создаёт директорию, если её нет
// @Tags File Management
// @Accept json
// @Produce json
// @Param request body models.SetOutputPathRequest true "Новый путь"
// @Success 200 {object} models.FileConfig "Обновлённый путь"
// @Failure 400 {string} string "Некорректный запрос"
// @Failure 500 {string} string "Ошибка создания директории"
// @Router /api/v1/file-config/output-path [put]
func (h *Handler) SetOutputPathHandler(w http.ResponseWriter, r *http.Request) {
	var req models.SetOutputPathRequest

	// Парсим тело запроса
	err := json.NewDecoder(r.Body).Decode(&req)
	if err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	// Валидируем путь
	if req.Path == "" {
		http.Error(w, "Path cannot be empty", http.StatusBadRequest)
		return
	}

	// Устанавливаем новый путь через FileService (который делегирует ConfigService)
	err = h.fileService.SetOutputPath(req.Path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Возвращаем обновлённый путь
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(models.FileConfig{
		OutputPath: h.fileService.GetOutputPath(),
	})
}
