package config

import (
	"fmt"
	"io/ioutil"
	"os"
	"path/filepath"
	_ "path/filepath"
	"sync"
	_ "sync"

	"gopkg.in/yaml.v2"
)

type Config struct {
	Server struct {
		Port string `yaml:"port"`
	} `yaml:"server"`
	Generator struct {
		MinSizeMB               int    `yaml:"min_size_mb"`
		MaxSizeMB               int    `yaml:"max_size_mb"`
		OutputPath              string `yaml:"output_path"`
		CreationDurationHours   int    `yaml:"creation_duration_hours"`    // длительность генерации в часах
		GenerationRatePerMinute int    `yaml:"generation_rate_per_minute"` // частота в минуту
	} `yaml:"generator"`
}

// RuntimeConfig хранит актуальные настройки, которые могут меняться в рантайме
type RuntimeConfig struct {
	OutputPath string // динамически обновляемый путь
}

// ConfigService управляет конфигурацией и её динамическим обновлением
type ConfigService struct {
	Cfg        *Config
	runtimeCfg *RuntimeConfig
	mu         sync.RWMutex
}

func NewConfigService(cfg *Config) *ConfigService {
	return &ConfigService{
		Cfg: cfg,
		runtimeCfg: &RuntimeConfig{
			OutputPath: cfg.Generator.OutputPath, // начальное значение из YAML
		},
	}
}

// SetOutputPath обновляет путь вывода и создаёт директорию
func (cs *ConfigService) SetOutputPath(newPath string) error {
	cs.mu.Lock()
	defer cs.mu.Unlock()

	// Создаём директорию, если её нет
	if err := cs.createDirectoryIfNotExists(newPath); err != nil {
		return err
	}

	// Обновляем рантайм‑конфигурацию
	cs.runtimeCfg.OutputPath = newPath
	return nil
}

// GetOutputPath возвращает актуальный путь (из рантайм‑конфига), гарантируя абсолютность
func (cs *ConfigService) GetOutputPath() string {
	cs.mu.RLock()
	defer cs.mu.RUnlock()

	path := cs.runtimeCfg.OutputPath

	// Если путь относительный, делаем его абсолютным
	if !filepath.IsAbs(path) {
		path = filepath.Join("/", path)
	}

	return path
}

// createDirectoryIfNotExists создаёт директорию с правами 0755
func (cs *ConfigService) createDirectoryIfNotExists(path string) error {
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		if err := os.MkdirAll(path, 0755); err != nil {
			return fmt.Errorf("failed to create directory %s: %w", path, err)
		}
	} else if err != nil {
		return fmt.Errorf("failed to stat path %s: %w", path, err)
	} else if !info.IsDir() {
		return fmt.Errorf("path '%s' exists but is not a directory", path)
	}
	return nil
}

// LoadConfig теперь возвращает ConfigService
func LoadConfig(path string) (*ConfigService, error) {
	// Проверяем существование файла
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return nil, fmt.Errorf("config file does not exist: %s", path)
	}

	data, err := ioutil.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var cfg Config
	err = yaml.Unmarshal(data, &cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to parse config: %v", err)
	}

	// Создаём папку для вывода, если её нет (из YAML)
	if err := os.MkdirAll(cfg.Generator.OutputPath, 0755); err != nil {
		return nil, fmt.Errorf("failed to create output directory: %v", err)
	}

	// Возвращаем сервис с инициализированной рантайм‑конфигурацией
	return NewConfigService(&cfg), nil
}
