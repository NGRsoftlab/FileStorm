package models

import "time"

var SupportedFileTypes = map[string]bool{
	"binary": true,
	"text":   true,
	"json":   true,
	"pdf":    true,
}

func (r BatchGenerateRequest) EffectiveDurationMinutes() int {
	if r.DurationMinutes > 0 {
		return r.DurationMinutes
	}
	if r.DurationHours > 0 {
		return int(r.DurationHours * 60)
	}
	return 0
}

func (r BatchGenerateRequest) TotalFiles() int {
	if r.Count > 0 {
		return r.Count
	}
	return r.RatePerMinute * r.EffectiveDurationMinutes()
}

// GenerationTask представляет задачу пакетной генерации
type GenerationTask struct {
	ID              string    `json:"id"`
	StartTime       time.Time `json:"start_time"`
	Status          string    `json:"status"` // "running", "completed", "cancelled"
	Generated       int       `json:"generated_files"`
	Total           int       `json:"total_files"`
	SizeMB          int       `json:"size_mb"`
	DurationMinutes int       `json:"duration_minutes"`
}

// BatchGenerateRequest параметры для пакетной генерации файлов
type BatchGenerateRequest struct {
	SizeMB          int     `json:"size_mb" example:"10"`
	DurationMinutes int     `json:"duration_minutes" example:"30"`
	DurationHours   float64 `json:"duration_hours,omitempty" example:"2.0"`
	RatePerMinute   int     `json:"rate_per_minute" example:"5"`
	FileType        string  `json:"file_type" example:"binary"`
	Count           int     `json:"count,omitempty"`
}

// BatchGenerateResponse ответ после пакетной генерации
type BatchGenerateResponse struct {
	Message   string   `json:"message"`
	Filenames []string `json:"filenames,omitempty"`
	Count     int      `json:"count"`
	TaskID    string   `json:"task_id,omitempty"`
}
