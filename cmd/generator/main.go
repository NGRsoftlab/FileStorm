package main

import (
	"file-generator/internal/api"
	"file-generator/internal/config"
	"log"
	"net/http"

	_ "file-generator/docs"

	_ "github.com/swaggo/http-swagger"
	httpSwagger "github.com/swaggo/http-swagger"
	_ "github.com/swaggo/swag"

	"github.com/gorilla/mux"
	_ "github.com/gorilla/mux"
)

func main() {
	log.Println("Loading configuration...")
	// Теперь LoadConfig возвращает ConfigService, а не просто Config
	configService, err := config.LoadConfig("configs/config.yaml")
	if err != nil {
		log.Fatal("Failed to load config:", err)
	}

	// Получаем начальные значения для логирования
	initialOutputPath := configService.GetOutputPath()
	serverPort := configService.Cfg.Server.Port

	log.Printf("Configuration loaded: port=%s, output_path=%s", serverPort, initialOutputPath)

	// Передаём ConfigService в обработчик вместо простой Config
	handler := api.NewHandler(configService)

	// Роутер Gorilla Mux
	r := mux.NewRouter()

	// Основные эндпоинты
	r.HandleFunc("/api/v1/status", handler.StatusHandler).Methods("GET")
	r.HandleFunc("/api/v1/batch-generate", handler.BatchGenerateHandler).Methods("POST")
	r.HandleFunc("/api/v1/batch-generate/{task_id}/cancel", handler.CancelGenerationHandler).Methods("POST")
	r.HandleFunc("/api/v1/batch-generate/{task_id}/status", handler.GetGenerationStatusHandler).Methods("GET")

	// Эндпоинты для управления путями папок для загрузки файлов
	r.HandleFunc("/api/v1/file-config/output-path", handler.GetOutputPathHandler).Methods("GET")
	r.HandleFunc("/api/v1/file-config/output-path", handler.SetOutputPathHandler).Methods("PUT")

	// Swagger UI
	r.PathPrefix("/swagger/").Handler(httpSwagger.WrapHandler)

	log.Printf("Starting server on port %s...", serverPort)

	// Запускаем сервер с роутером Mux
	err = http.ListenAndServe(":"+serverPort, r)
	if err != nil {
		log.Fatal("Server failed to start:", err)
	}
}
