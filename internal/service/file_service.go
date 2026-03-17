package service

import (
	"file-generator/internal/config"
	_ "path/filepath"
)

type FileService struct {
	configService *config.ConfigService // заменяем прямую ссылку на конфигурацию
}

// NewFileService теперь принимает ConfigService вместо defaultOutputPath
func NewFileService(configService *config.ConfigService) *FileService {
	return &FileService{
		configService: configService,
	}
}

// GetOutputPath возвращает актуальный путь из ConfigService
func (fs *FileService) GetOutputPath() string {
	return fs.configService.GetOutputPath()
}

// SetOutputPath обновляет путь через ConfigService
func (fs *FileService) SetOutputPath(newPath string) error {
	// Используем логику ConfigService для обновления пути (она уже содержит проверку и создание директории)
	return fs.configService.SetOutputPath(newPath)
}
