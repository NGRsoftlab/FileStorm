package validation

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

type HTTP struct {
	Service       *Service
	token         string
	key           []byte
	SecureCookie  bool
	mu            sync.Mutex
	loginWindow   time.Time
	loginAttempts int
}

func NewHTTP(service *Service, token string, secure bool) *HTTP {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		panic(err)
	}
	return &HTTP{Service: service, token: token, key: key, SecureCookie: secure}
}

func response(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func failure(w http.ResponseWriter, status int, message string) {
	response(w, status, map[string]string{"error": message})
}
func decode(w http.ResponseWriter, r *http.Request, value any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 64*1024)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		failure(w, 400, "Некорректный JSON или слишком большой запрос")
		return false
	}
	if decoder.Decode(new(any)) != io.EOF {
		failure(w, 400, "Ожидается один JSON-объект")
		return false
	}
	return true
}
func sameSecret(a, b string) bool {
	one := sha256.Sum256([]byte(a))
	two := sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(one[:], two[:]) == 1
}
func (h *HTTP) sign(payload string) string {
	mac := hmac.New(sha256.New, h.key)
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
func (h *HTTP) authenticated(r *http.Request) bool {
	if header := r.Header.Get("Authorization"); strings.HasPrefix(header, "Bearer ") {
		return sameSecret(strings.TrimPrefix(header, "Bearer "), h.token)
	}
	cookie, err := r.Cookie("validation_session")
	if err != nil {
		return false
	}
	parts := strings.Split(cookie.Value, ".")
	if len(parts) != 3 {
		return false
	}
	expiry, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || time.Now().Unix() > expiry {
		return false
	}
	return sameSecret(h.sign(parts[0]+"."+parts[1]), parts[2])
}
func (h *HTTP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if h.Service == nil || len(h.token) < 24 {
		failure(w, 503, "Проверка результатов отключена. Настройте VALIDATION_ADMIN_TOKEN (не менее 24 символов) и контейнер валидаторов.")
		return
	}
	if r.Method != "GET" {
		if origin := r.Header.Get("Origin"); origin != "" {
			parsed, err := url.Parse(origin)
			if err != nil || parsed.Host != r.Host || (parsed.Scheme != "http" && parsed.Scheme != "https") {
				failure(w, 403, "Недопустимый источник запроса")
				return
			}
		}
		if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			failure(w, 403, "Межсайтовый запрос запрещён")
			return
		}
	}
	endpoint := strings.TrimPrefix(r.URL.Path, "/api/v1/validation/")
	if endpoint == "session" && r.Method == "POST" {
		h.login(w, r)
		return
	}
	if !h.authenticated(r) {
		failure(w, 401, "Требуется вход в раздел проверки")
		return
	}
	switch {
	case endpoint == "session" && r.Method == "GET":
		response(w, 200, map[string]bool{"authenticated": true})
	case endpoint == "session" && r.Method == "DELETE":
		http.SetCookie(w, &http.Cookie{Name: "validation_session", Path: "/api/v1/validation", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: h.SecureCookie})
		response(w, 200, map[string]bool{"authenticated": false})
	case endpoint == "config" && r.Method == "GET":
		c, err := h.Service.Config()
		if err != nil {
			failure(w, 500, "Не удалось прочитать настройки")
			return
		}
		response(w, 200, c)
	case endpoint == "config" && r.Method == "PUT":
		var c Config
		if !decode(w, r, &c) {
			return
		}
		if err := h.Service.Save(c); err != nil {
			code := 400
			if err == ErrRunning {
				code = 409
			}
			failure(w, code, err.Error())
			return
		}
		response(w, 200, c.Public())
	case endpoint == "status" && r.Method == "GET":
		state, err := h.Service.Status(r.Context())
		if err != nil {
			failure(w, 500, "Не удалось прочитать результаты")
			return
		}
		response(w, 200, state)
	case endpoint == "results" && r.Method == "GET":
		rows, err := h.Service.Results()
		if err != nil {
			failure(w, 500, "Не удалось прочитать результаты")
			return
		}
		response(w, 200, rows)
	case endpoint == "scan" && r.Method == "POST":
		h.start(w, h.Service.Scan())
	case endpoint == "cancel" && r.Method == "POST":
		h.Service.Cancel()
		response(w, 202, map[string]string{"message": "Остановка запрошена"})
	case endpoint == "retry" && r.Method == "POST":
		var body struct {
			ID string `json:"id"`
		}
		if !decode(w, r, &body) {
			return
		}
		h.start(w, h.Service.Retry(body.ID))
	case endpoint == "test" && r.Method == "POST":
		folders, err := h.Service.Test(r.Context())
		if err != nil {
			failure(w, 400, err.Error())
			return
		}
		ok := true
		for _, f := range folders {
			ok = ok && f.OK
		}
		response(w, 200, map[string]any{"ok": ok, "folders": folders})
	case endpoint == "fingerprint" && r.Method == "POST":
		var body struct {
			Host string `json:"host"`
			Port int    `json:"port"`
		}
		if !decode(w, r, &body) {
			return
		}
		pin, err := ProbeFingerprint(r.Context(), body.Host, body.Port)
		if err != nil {
			failure(w, 400, err.Error())
			return
		}
		response(w, 200, map[string]string{"fingerprint": pin})
	case endpoint == "export" && r.Method == "GET":
		h.export(w)
	default:
		failure(w, 404, "Неизвестный метод проверки результатов")
	}
}
func (h *HTTP) start(w http.ResponseWriter, err error) {
	if err != nil {
		code := 400
		if err == ErrRunning {
			code = 409
		}
		failure(w, code, err.Error())
		return
	}
	response(w, 202, map[string]string{"message": "Проверка запущена"})
}
func (h *HTTP) login(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	if time.Since(h.loginWindow) > time.Minute {
		h.loginWindow = time.Now()
		h.loginAttempts = 0
	}
	h.loginAttempts++
	limited := h.loginAttempts > 20
	h.mu.Unlock()
	if limited {
		failure(w, 429, "Слишком много попыток входа. Подождите минуту.")
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	if !decode(w, r, &body) {
		return
	}
	if !sameSecret(body.Token, h.token) {
		failure(w, 401, "Неверный ключ доступа")
		return
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		failure(w, 500, "Не удалось создать сессию")
		return
	}
	payload := fmt.Sprint(time.Now().Add(8*time.Hour).Unix()) + "." + base64.RawURLEncoding.EncodeToString(nonce)
	http.SetCookie(w, &http.Cookie{Name: "validation_session", Value: payload + "." + h.sign(payload), Path: "/api/v1/validation", MaxAge: 8 * 3600, HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: h.SecureCookie})
	response(w, 200, map[string]bool{"authenticated": true})
}
func csvSafe(value string) string {
	trimmed := strings.TrimLeft(value, " \t\r\n")
	if strings.HasPrefix(trimmed, "=") || strings.HasPrefix(trimmed, "+") || strings.HasPrefix(trimmed, "-") || strings.HasPrefix(trimmed, "@") {
		return "'" + value
	}
	return value
}
func (h *HTTP) export(w http.ResponseWriter) {
	rows, err := h.Service.Results()
	if err != nil {
		failure(w, 500, "Не удалось прочитать результаты")
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename=validation-results.csv")
	writer := csv.NewWriter(w)
	defer writer.Flush()
	writer.Write([]string{"name", "path", "status", "profile", "validator", "version", "details", "sha256", "source_task_id"})
	for _, row := range rows {
		for _, check := range row.Checks {
			record := []string{row.Name, row.Path, check.Status, check.Profile, check.Validator, check.Version, check.Details, row.SHA256, row.SourceTaskID}
			for i := range record {
				record[i] = csvSafe(record[i])
			}
			writer.Write(record)
		}
	}
}
