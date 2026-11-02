package validation

import (
	"encoding/base64"
	"fmt"
	"net"
	"path"
	"strings"
	"time"
)

var OfficeVersions = []string{"Office2007", "Office2010", "Office2013", "Office2016", "Office2019", "Office2021", "Microsoft365"}

type Config struct {
	Name            string   `json:"name" example:"Получатель"`
	Host            string   `json:"host" example:"10.130.7.35"`
	Port            int      `json:"port" example:"22" minimum:"1" maximum:"65535"`
	Username        string   `json:"username" example:"reader"`
	AuthMethod      string   `json:"auth_method" example:"password" enums:"key,password"`
	Password        string   `json:"password,omitempty"`
	PrivateKey      string   `json:"private_key,omitempty"`
	Passphrase      string   `json:"passphrase,omitempty"`
	HasPassword     bool     `json:"has_password"`
	HasPrivateKey   bool     `json:"has_private_key"`
	HasPassphrase   bool     `json:"has_passphrase"`
	Fingerprint     string   `json:"fingerprint"`
	Folders         []string `json:"folders" example:"/incoming,/processed" minItems:"1" maxItems:"20"`
	Recursive       bool     `json:"recursive" example:"true"`
	PDFEnabled      bool     `json:"pdf_enabled" example:"true"`
	PDFMode         string   `json:"pdf_mode" example:"strict" enums:"strict,relaxed"`
	OfficeEnabled   bool     `json:"office_enabled" example:"true"`
	OfficeVersions  []string `json:"office_versions" example:"Microsoft365" enums:"Office2007,Office2010,Office2013,Office2016,Office2019,Office2021,Microsoft365"`
	AutoEnabled     bool     `json:"auto_enabled"`
	IntervalSeconds int      `json:"interval_seconds" example:"60" minimum:"10" maximum:"86400"`
	SettleSeconds   int      `json:"settle_seconds" example:"15" minimum:"1" maximum:"300"`
	MaxFileMB       int      `json:"max_file_mb" example:"256" minimum:"1" maximum:"256"`
	Workers         int      `json:"workers" example:"2" minimum:"1" maximum:"4"`
	TimeoutSeconds  int      `json:"timeout_seconds" example:"60" minimum:"5" maximum:"300"`
}

func DefaultConfig() Config {
	return Config{Name: "Приёмный сервер", Port: 22, AuthMethod: "key", Folders: []string{}, Recursive: true, PDFEnabled: true, PDFMode: "strict", OfficeEnabled: true, OfficeVersions: []string{"Microsoft365"}, IntervalSeconds: 60, SettleSeconds: 15, MaxFileMB: 256, Workers: 2, TimeoutSeconds: 60}
}

func (c Config) Public() Config {
	c.HasPassword = c.Password != ""
	c.HasPrivateKey = c.PrivateKey != ""
	c.HasPassphrase = c.Passphrase != ""
	c.Password = ""
	c.PrivateKey = ""
	c.Passphrase = ""
	return c
}

func (c Config) Validate() error {
	if net.ParseIP(c.Host) == nil {
		return fmt.Errorf("Укажите корректный IP-адрес сервера")
	}
	if c.Port < 1 || c.Port > 65535 || strings.TrimSpace(c.Username) == "" {
		return fmt.Errorf("Укажите SSH-порт и пользователя")
	}
	if c.Name == "" || len(c.Name) > 128 || len(c.Username) > 128 {
		return fmt.Errorf("Некорректное название или имя пользователя")
	}
	if c.AuthMethod != "key" && c.AuthMethod != "password" {
		return fmt.Errorf("Выберите ключ или пароль SSH")
	}
	if (c.AuthMethod == "password" && c.Password == "") || (c.AuthMethod == "key" && c.PrivateKey == "") {
		return fmt.Errorf("Не заданы данные авторизации SSH")
	}
	if len(c.PrivateKey) > 32768 || len(c.Password) > 4096 || len(c.Passphrase) > 4096 {
		return fmt.Errorf("Слишком длинные данные авторизации")
	}
	decoded, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(c.Fingerprint, "SHA256:"))
	if !strings.HasPrefix(c.Fingerprint, "SHA256:") || err != nil || len(decoded) != 32 {
		return fmt.Errorf("Нужен подтверждённый SHA256-отпечаток SSH-сервера")
	}
	if len(c.Folders) == 0 || len(c.Folders) > 20 {
		return fmt.Errorf("Укажите от 1 до 20 папок")
	}
	for _, folder := range c.Folders {
		if !path.IsAbs(folder) || path.Clean(folder) != folder || strings.ContainsAny(folder, "\x00\r\n") || len(folder) > 4096 {
			return fmt.Errorf("Укажите абсолютные нормализованные пути папок")
		}
	}
	if c.PDFMode != "strict" && c.PDFMode != "relaxed" {
		return fmt.Errorf("Режим PDF: strict или relaxed")
	}
	if !c.PDFEnabled && !c.OfficeEnabled {
		return fmt.Errorf("Выберите хотя бы один валидатор")
	}
	if c.OfficeEnabled && len(c.OfficeVersions) == 0 {
		return fmt.Errorf("Выберите хотя бы одну версию Office")
	}
	seen := map[string]bool{}
	for _, version := range c.OfficeVersions {
		valid := false
		for _, known := range OfficeVersions {
			if version == known {
				valid = true
			}
		}
		if !valid || seen[version] {
			return fmt.Errorf("Некорректная или повторная версия Office")
		}
		seen[version] = true
	}
	if c.IntervalSeconds < 10 || c.IntervalSeconds > 86400 || c.SettleSeconds < 1 || c.SettleSeconds > 300 || c.Workers < 1 || c.Workers > 4 || c.TimeoutSeconds < 5 || c.TimeoutSeconds > 300 || c.MaxFileMB < 1 || c.MaxFileMB > 256 {
		return fmt.Errorf("Лимиты: интервал 10–86400 с, стабилизация 1–300 с, потоки 1–4, таймаут 5–300 с, размер 1–256 МиБ")
	}
	return nil
}

type Check struct {
	Status    string `json:"status"`
	Details   string `json:"details"`
	Validator string `json:"validator"`
	Version   string `json:"version"`
	Profile   string `json:"profile"`
}

type Result struct {
	ID           string     `json:"id"`
	Path         string     `json:"path"`
	Name         string     `json:"name"`
	Format       string     `json:"format"`
	Size         int64      `json:"size"`
	MTime        time.Time  `json:"mtime"`
	Status       string     `json:"status"`
	CheckedAt    *time.Time `json:"checked_at,omitempty"`
	SHA256       string     `json:"sha256,omitempty"`
	Checks       []Check    `json:"checks"`
	SourceTaskID string     `json:"source_task_id,omitempty"`
	SourceStatus string     `json:"source_status,omitempty"`
	Scope        string     `json:"-"`
	Policy       string     `json:"-"`
}

type Source struct {
	Name      string    `json:"name"`
	TaskID    string    `json:"task_id"`
	Format    string    `json:"format"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

type Status struct {
	Running         bool           `json:"running"`
	LastStarted     *time.Time     `json:"last_started,omitempty"`
	LastFinished    *time.Time     `json:"last_finished,omitempty"`
	LastError       string         `json:"last_error"`
	Scanned         int            `json:"scanned"`
	Queued          int            `json:"queued"`
	Checked         int            `json:"checked"`
	Counts          map[string]int `json:"counts"`
	WorkerAvailable bool           `json:"worker_available"`
	WorkerError     string         `json:"worker_error"`
}
