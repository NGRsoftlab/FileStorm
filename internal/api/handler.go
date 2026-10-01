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
	"context"
	"encoding/json"
	"file-generator/internal/buildinfo"
	"file-generator/internal/config"
	"file-generator/internal/generator"
	"file-generator/internal/models"
	"file-generator/internal/monitor"
	"file-generator/internal/service"
	"fmt"
	"log"
	"net/http"

	"github.com/gorilla/mux"
)

type Handler struct {
	fileService   *service.FileService
	configService *config.ConfigService // заменяем cfg на configService
	generator     *generator.Generator
	machine       *monitor.Collector
}

// NewHandler теперь принимает ConfigService вместо Config
func NewHandler(configService *config.ConfigService) *Handler {
	h := &Handler{
		fileService:   service.NewFileService(configService),
		configService: configService,
		generator:     generator.NewGenerator(configService.GetOutputPath()),
	}
	h.machine = monitor.New(configService.GetOutputPath, h.generator.Metrics)
	return h
}

func (h *Handler) StartMonitoring(ctx context.Context) { h.machine.Start(ctx) }

func (h *Handler) SetOutputObserver(observer func(string, string, string, bool)) {
	h.generator.SetOutputObserver(observer)
}

// MachineMetricsHandler returns the last hour of server-side samples.
// @Summary Метрики машины за последний час
// @Tags System
// @Produce json
// @Success 200 {object} monitor.History
// @Router /monitoring/machine [get]
func (h *Handler) MachineMetricsHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(h.machine.History())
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

// ListTasksHandler returns a fresh snapshot, independent of browser state.
// @Summary Список задач текущего процесса сервера
// @Tags Generation
// @Produce json
// @Success 200 {array} models.GenerationTask
// @Router /api/v1/tasks [get]
func (h *Handler) ListTasksHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(h.generator.ListTasks())
}

// BuildInfoHandler returns the version of the running binary.
// @Summary Версия текущей сборки
// @Tags System
// @Produce json
// @Success 200 {object} buildinfo.Info
// @Router /api/v1/version [get]
func (h *Handler) BuildInfoHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(buildinfo.Current())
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
	filename := mux.Vars(r)["filename"]
	if filename == "" {
		http.Error(w, "Filename cannot be empty", http.StatusBadRequest)
		return
	}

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
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type")

	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusOK)
		return
	}

	var req models.BatchGenerateRequest
	err := json.NewDecoder(r.Body).Decode(&req)
	if err != nil {
		log.Printf("[ERROR] Failed to parse request JSON: %v", err)
		http.Error(w, "Invalid request format", http.StatusBadRequest)
		return
	}

	minSize := h.configService.Cfg.Generator.MinSizeMB
	maxSize := h.configService.Cfg.Generator.MaxSizeMB

	mode := req.EffectiveMode()
	if !models.SupportedModes[mode] {
		http.Error(w, "Unsupported mode. Supported: uniform, bursty, malicious, mixed", http.StatusBadRequest)
		return
	}

	if mode == models.ModeMixed {
		if req.SamplePercent < 0 || req.SamplePercent > 100 {
			http.Error(w, "Sample percent must be between 0 and 100", http.StatusBadRequest)
			return
		}
		if req.EffectiveLoadMode() != models.ModeUniform && req.EffectiveLoadMode() != models.ModeBursty {
			http.Error(w, "Load mode must be uniform or bursty", http.StatusBadRequest)
			return
		}
		if req.SizeMode != "" && req.SizeMode != "fixed" && req.SizeMode != "range" {
			http.Error(w, "Size mode must be fixed or range", http.StatusBadRequest)
			return
		}
	}
	requestMinSize, requestMaxSize := req.EffectiveSizeRange()
	if req.HasSyntheticFiles() && (requestMinSize < minSize || requestMaxSize > maxSize || requestMinSize > requestMaxSize) {
		http.Error(w, fmt.Sprintf("Size must be between %g and %g MB, and min_size_mb must be <= max_size_mb", minSize, maxSize), http.StatusBadRequest)
		return
	}
	durationMinutes := req.EffectiveDurationMinutes()
	if req.RatePerMinute <= 0 {
		http.Error(w, "Rate must be positive", http.StatusBadRequest)
		return
	}

	fileTypes := req.EffectiveFileTypes()
	if req.HasSampleFiles() {
		sampleTypes := req.EffectiveMaliciousTypes()
		if len(sampleTypes) == 0 {
			http.Error(w, "Не переданы malicious_types. Обновите страницу и выберите форматы во вкладке Malicious.", http.StatusBadRequest)
			return
		}
		for _, maliciousType := range sampleTypes {
			if !models.SupportedMaliciousTypes[maliciousType] {
				http.Error(w, fmt.Sprintf("Unsupported malicious format %q. Supported: doc, docm, docx, pdf, ppsx, ppt, pptm, pptx, rar, xls, xlsm, xlsx, zip", maliciousType), http.StatusBadRequest)
				return
			}
			if !h.generator.HasMaliciousSamples(maliciousType) {
				http.Error(w, fmt.Sprintf("No malicious samples available for format %s", maliciousType), http.StatusBadRequest)
				return
			}
		}
		req.MaliciousTypes = sampleTypes
	}
	if req.HasSyntheticFiles() && len(fileTypes) == 0 {
		http.Error(w, "At least one file type is required", http.StatusBadRequest)
		return
	}

	if req.HasSyntheticFiles() {
		for _, fileType := range fileTypes {
			if !models.SupportedFileTypes[fileType] {
				http.Error(w, "Unsupported file type. Supported: text, json, pdf, exe, binary, zip, zip_password", http.StatusBadRequest)
				return
			}
		}

		if requestContainsArchive(fileTypes) {
			if req.ArchiveDepth == 0 {
				req.ArchiveDepth = 1
			}
			if req.ArchiveDepth < 1 || req.ArchiveDepth > 5 {
				http.Error(w, "Archive depth must be between 1 and 5", http.StatusBadRequest)
				return
			}
		}

		if requestContainsPasswordArchive(fileTypes) {
			if req.ArchivePasswordMode == "" {
				req.ArchivePasswordMode = models.ArchivePasswordModeStatic
			}
			if !models.SupportedArchivePasswordModes[req.ArchivePasswordMode] {
				http.Error(w, "Archive password mode must be static or dynamic", http.StatusBadRequest)
				return
			}
			if req.ArchivePasswordMode == models.ArchivePasswordModeStatic && req.ArchivePassword == "" {
				http.Error(w, "Archive password is required for static password-protected ZIP files", http.StatusBadRequest)
				return
			}
		}
	}

	if mode == models.ModeUniform && len(fileTypes) > 1 {
		http.Error(w, "Uniform mode supports one file type. Use bursty mode for multiple file types", http.StatusBadRequest)
		return
	}

	totalFiles := req.TotalFiles()
	if totalFiles <= 0 {
		http.Error(w, "Total files must be positive. Use duration_minutes or count", http.StatusBadRequest)
		return
	}

	log.Printf("[INFO] Starting %s generation: %g-%g MB, types: %v, over %d minutes at %d/min",
		mode, requestMinSize, requestMaxSize, fileTypes, durationMinutes, req.RatePerMinute)

	taskID, err := h.generator.GenerateBatchFiles(req)
	if err != nil {
		log.Printf("[ERROR] Batch generation failed: %v", err)
		http.Error(w, "Batch generation failed", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(models.BatchGenerateResponse{
		Message: "Batch generation started",
		TaskID:  taskID,
		Count:   totalFiles,
	})
}

func requestContainsArchive(fileTypes []string) bool {
	for _, fileType := range fileTypes {
		if fileType == "zip" || fileType == "zip_password" {
			return true
		}
	}
	return false
}

func requestContainsPasswordArchive(fileTypes []string) bool {
	for _, fileType := range fileTypes {
		if fileType == "zip_password" {
			return true
		}
	}
	return false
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
	h.generator.SetOutputPath(h.fileService.GetOutputPath())

	// Возвращаем обновлённый путь
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(models.FileConfig{
		OutputPath: h.fileService.GetOutputPath(),
	})
}
