package models

import (
	"strings"
	"time"
)

var SupportedFileTypes = map[string]bool{
	"binary":       true,
	"text":         true,
	"json":         true,
	"pdf":          true,
	"exe":          true,
	"zip":          true,
	"zip_password": true,
}

var SupportedMaliciousTypes = map[string]bool{
	"doc":  true,
	"docm": true,
	"docx": true,
	"pdf":  true,
	"ppsx": true,
	"ppt":  true,
	"pptm": true,
	"pptx": true,
	"rar":  true,
	"xls":  true,
	"xlsm": true,
	"xlsx": true,
	"zip":  true,
}

const (
	ModeUniform   = "uniform"
	ModeBursty    = "bursty"
	ModeMalicious = "malicious"
)

const (
	ArchivePasswordModeStatic  = "static"
	ArchivePasswordModeDynamic = "dynamic"
)

var SupportedModes = map[string]bool{
	ModeUniform:   true,
	ModeBursty:    true,
	ModeMalicious: true,
}

var SupportedArchivePasswordModes = map[string]bool{
	ArchivePasswordModeStatic:  true,
	ArchivePasswordModeDynamic: true,
}

func (r BatchGenerateRequest) EffectiveMode() string {
	if r.Mode == "" {
		return ModeUniform
	}
	return r.Mode
}

func (r BatchGenerateRequest) EffectiveFileTypes() []string {
	if len(r.FileTypes) > 0 {
		return r.FileTypes
	}
	if r.FileType != "" {
		return []string{r.FileType}
	}
	return nil
}

func (r BatchGenerateRequest) EffectiveMaliciousTypes() []string {
	values := r.MaliciousTypes
	if values == nil {
		values = r.FileTypes
		if values == nil && r.FileType != "" && r.FileType != "binary" {
			values = []string{r.FileType}
		}
	}
	result := make([]string, 0, len(values))
	seen := make(map[string]bool)
	for _, value := range values {
		value = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(value)), ".")
		if value != "" && !seen[value] {
			result = append(result, value)
			seen[value] = true
		}
	}
	return result
}

func (r BatchGenerateRequest) EffectiveSizeRange() (float64, float64) {
	if r.EffectiveMode() == ModeBursty {
		minSize := r.MinSizeMB
		maxSize := r.MaxSizeMB

		if minSize == 0 {
			minSize = r.SizeMB
		}
		if maxSize == 0 {
			maxSize = r.SizeMB
		}
		return minSize, maxSize
	}

	return r.SizeMB, r.SizeMB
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
	SizeMB          float64   `json:"size_mb"`
	MinSizeMB       float64   `json:"min_size_mb,omitempty"`
	MaxSizeMB       float64   `json:"max_size_mb,omitempty"`
	DurationMinutes int       `json:"duration_minutes"`
	Mode            string    `json:"mode"`
	FileTypes       []string  `json:"file_types,omitempty"`
	ArchiveDepth    int       `json:"archive_depth,omitempty"`
	MaliciousTypes  []string  `json:"malicious_types,omitempty"`
}

// BatchGenerateRequest параметры для пакетной генерации файлов
type BatchGenerateRequest struct {
	SizeMB              float64  `json:"size_mb" example:"10"`
	MinSizeMB           float64  `json:"min_size_mb,omitempty" example:"0.1"`
	MaxSizeMB           float64  `json:"max_size_mb,omitempty" example:"100"`
	DurationMinutes     int      `json:"duration_minutes" example:"30"`
	DurationHours       float64  `json:"duration_hours,omitempty" example:"2.0"`
	RatePerMinute       int      `json:"rate_per_minute" example:"5"`
	FileType            string   `json:"file_type" example:"binary"`
	FileTypes           []string `json:"file_types,omitempty" example:"binary,json"`
	MaliciousTypes      []string `json:"malicious_types,omitempty" example:"docx,pdf"`
	Mode                string   `json:"mode,omitempty" example:"uniform"`
	ArchiveDepth        int      `json:"archive_depth,omitempty" example:"1"`
	ArchivePassword     string   `json:"archive_password,omitempty" example:"password"`
	ArchivePasswordMode string   `json:"archive_password_mode,omitempty" example:"static"`
	Count               int      `json:"count,omitempty"`
}

// BatchGenerateResponse ответ после пакетной генерации
type BatchGenerateResponse struct {
	Message   string   `json:"message"`
	Filenames []string `json:"filenames,omitempty"`
	Count     int      `json:"count"`
	TaskID    string   `json:"task_id,omitempty"`
}
