package models

import "time"

var SupportedFileTypes = map[string]bool{
	"binary": true,
	"text":   true,
	"json":   true,
	"pdf":    true, // добавлена поддержка PDF
}

// GenerationTask представляет задачу пакетной генерации
type GenerationTask struct {
	ID            string    `json:"id"`
	StartTime     time.Time `json:"start_time"`
	Status        string    `json:"status"` // "running", "completed", "cancelled"
	Generated     int       `json:"generated_files"`
	Total         int       `json:"total_files"`
	SizeMB        int       `json:"size_mb"`
	DurationHours int       `json:"duration_hours"`
}

// BatchGenerateRequest параметры для пакетной генерации файлов
type BatchGenerateRequest struct {
	SizeMB        int     `json:"size_mb" example:"10"`
	DurationHours float64 `json:"duration_hours" example:"2.0"`
	RatePerMinute int     `json:"rate_per_minute" example:"5"`
	FileType      string  `json:"file_type" example:"binary"`
	Count         int     `json:"count,omitempty"`
}

// BatchGenerateResponse ответ после пакетной генерации
type BatchGenerateResponse struct {
	Message   string   `json:"message"`
	Filenames []string `json:"filenames,omitempty"`
	Count     int      `json:"count"`
	TaskID    string   `json:"task_id,omitempty"`
}
