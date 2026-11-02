package main

import (
	"context"
	"file-generator/internal/api"
	"file-generator/internal/config"
	"file-generator/internal/validation"
	"file-generator/web"
	"flag"
	"log"
	"net/http"
	"os"
	"path/filepath"

	_ "file-generator/docs"

	httpSwagger "github.com/swaggo/http-swagger"

	"github.com/gorilla/mux"
)

func main() {
	configPath := flag.String("config", "configs/config.yaml", "Configuration file")
	flag.Parse()
	log.Println("Loading configuration...")
	// Теперь LoadConfig возвращает ConfigService, а не просто Config
	configService, err := config.LoadConfig(*configPath)
	if err != nil {
		log.Fatal("Failed to load config:", err)
	}

	// Получаем начальные значения для логирования
	initialOutputPath := configService.GetOutputPath()
	serverPort := configService.Cfg.Server.Port

	log.Printf("Configuration loaded: port=%s, output_path=%s", serverPort, initialOutputPath)

	// Передаём ConfigService в обработчик вместо простой Config
	handler := api.NewHandler(configService)
	monitorContext, stopMonitoring := context.WithCancel(context.Background())
	defer stopMonitoring()
	handler.StartMonitoring(monitorContext)

	// Роутер Gorilla Mux
	r := mux.NewRouter()

	var validationService *validation.Service
	adminToken := os.Getenv("VALIDATION_ADMIN_TOKEN")
	if adminToken != "" {
		if len(adminToken) < 24 {
			log.Fatal("VALIDATION_ADMIN_TOKEN must contain at least 24 characters")
		}
		workerToken := os.Getenv("VALIDATION_WORKER_TOKEN")
		if len(workerToken) < 32 {
			log.Fatal("VALIDATION_WORKER_TOKEN must contain at least 32 characters")
		}
		dataDir := os.Getenv("VALIDATION_DATA_DIR")
		if dataDir == "" {
			dataDir = "validation-data"
		}
		store, err := validation.OpenStore(dataDir)
		if err != nil {
			log.Fatal("Cannot open validation storage: ", err)
		}
		defer store.Close()
		workerURL := os.Getenv("VALIDATION_WORKER_URL")
		if workerURL == "" {
			workerURL = "http://validation-worker:8080"
		}
		validationService, err = validation.NewService(monitorContext, store, validation.NewWorker(workerURL, workerToken), filepath.Join(dataDir, "tmp"))
		if err != nil {
			log.Fatal("Cannot start validation: ", err)
		}
		defer validationService.Close()
		handler.SetOutputObserver(validationService.RecordSource)
	}
	r.PathPrefix("/api/v1/validation/").Handler(validation.NewHTTP(validationService, adminToken, os.Getenv("VALIDATION_COOKIE_SECURE") != "false"))

	// Основные эндпоинты
	r.HandleFunc("/api/v1/status", handler.StatusHandler).Methods("GET")
	r.HandleFunc("/api/v1/version", handler.BuildInfoHandler).Methods("GET")
	r.HandleFunc("/api/v1/tasks", handler.ListTasksHandler).Methods("GET")
	r.HandleFunc("/api/v1/monitoring/machine", handler.MachineMetricsHandler).Methods("GET")
	r.HandleFunc("/api/v1/batch-generate", handler.BatchGenerateHandler).Methods("POST", "OPTIONS")
	r.HandleFunc("/api/v1/batch-generate/{task_id}/cancel", handler.CancelGenerationHandler).Methods("POST")
	r.HandleFunc("/api/v1/batch-generate/{task_id}/status", handler.GetGenerationStatusHandler).Methods("GET")
	r.HandleFunc("/api/v1/files", handler.ListFilesHandler).Methods("GET")
	r.HandleFunc("/api/v1/files/{filename}", handler.DeleteFileHandler).Methods("DELETE")

	// Эндпоинты для управления путями папок для загрузки файлов
	r.HandleFunc("/api/v1/file-config/output-path", handler.GetOutputPathHandler).Methods("GET")
	r.HandleFunc("/api/v1/file-config/output-path", handler.SetOutputPathHandler).Methods("PUT")

	// Swagger UI
	r.PathPrefix("/swagger/").Handler(httpSwagger.WrapHandler)
	r.PathPrefix("/").Handler(web.Handler())

	log.Printf("Starting server on port %s...", serverPort)

	// Запускаем сервер с роутером Mux
	err = http.ListenAndServe(":"+serverPort, r)
	if err != nil {
		log.Fatal("Server failed to start:", err)
	}
}
