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
	response(w, status, ErrorResponse{Error: message})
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
	// @Summary Проверить текущую сессию
	// @Tags Validation Auth
	// @Produce json
	// @Security ValidationBearer
	// @Success 200 {object} SessionResponse
	// @Failure 401,503 {object} ErrorResponse
	// @Router /validation/session [get]
	case endpoint == "session" && r.Method == "GET":
		response(w, 200, SessionResponse{Authenticated: true})
	// @Summary Выйти из cookie-сессии
	// @Description Удаляет cookie браузера. Не отзывает токен администратора и не удаляет его из Authorize в Swagger UI.
	// @Tags Validation Auth
	// @Produce json
	// @Security ValidationBearer
	// @Success 200 {object} SessionResponse
	// @Header 200 {string} Set-Cookie "Удаление validation_session"
	// @Failure 401,403,503 {object} ErrorResponse
	// @Router /validation/session [delete]
	case endpoint == "session" && r.Method == "DELETE":
		http.SetCookie(w, &http.Cookie{Name: "validation_session", Path: "/api/v1/validation", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: h.SecureCookie})
		response(w, 200, SessionResponse{Authenticated: false})
	// @Summary Получить сохранённый SSH-профиль и правила проверки
	// @Description password, private_key и passphrase отсутствуют в ответе. Флаги has_* показывают наличие сохранённых секретов. До первой настройки возвращается профиль с пустым host и folders.
	// @Tags Validation Settings
	// @Produce json
	// @Security ValidationBearer
	// @Success 200 {object} Config
	// @Failure 401,500,503 {object} ErrorResponse
	// @Router /validation/config [get]
	case endpoint == "config" && r.Method == "GET":
		c, err := h.Service.Config()
		if err != nil {
			failure(w, 500, "Не удалось прочитать настройки")
			return
		}
		response(w, 200, c)
	// @Summary Сохранить SSH-профиль и правила проверки
	// @Description Полная замена настроек, не PATCH. Пустые секреты сохраняют прежние; для нового private_key пустой passphrase означает ключ без пароля. Требуются IP, папки и независимо подтверждённый SHA256-отпечаток. office_versions поддерживает несколько профилей; все версии выбираются передачей семи значений. Изменение запрещено во время проверки. Секреты в ответ не возвращаются; актуальные has_* перечитайте через GET /validation/config.
	// @Tags Validation Settings
	// @Accept json
	// @Produce json
	// @Security ValidationBearer
	// @Param request body Config true "Полный профиль; has_* не управляют сохранением секретов"
	// @Success 200 {object} Config
	// @Failure 400,401,403,409,503 {object} ErrorResponse
	// @Router /validation/config [put]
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
	// @Summary Статус сканирования и готовность валидаторов
	// @Description Счётчики относятся к последним результатам текущего профиля. Текущий запуск хранится в памяти, результаты в БД. worker_available=false не превращает документы в невалидные.
	// @Tags Validation
	// @Produce json
	// @Security ValidationBearer
	// @Success 200 {object} Status
	// @Failure 401,500,503 {object} ErrorResponse
	// @Router /validation/status [get]
	case endpoint == "status" && r.Method == "GET":
		state, err := h.Service.Status(r.Context())
		if err != nil {
			failure(w, 500, "Не удалось прочитать результаты")
			return
		}
		response(w, 200, state)
	// @Summary Последние результаты по файлам текущего профиля
	// @Description Массив без серверной пагинации. Каждый checks содержит отдельный профиль и версию валидатора. invalid означает несоответствие профилю, не обязательно повреждение. source_status=not_checked означает неизвестную исходную валидность. Оригиналы на SSH-сервере не меняются.
	// @Tags Validation
	// @Produce json
	// @Security ValidationBearer
	// @Success 200 {array} Result
	// @Failure 401,500,503 {object} ErrorResponse
	// @Router /validation/results [get]
	case endpoint == "results" && r.Method == "GET":
		rows, err := h.Service.Results()
		if err != nil {
			failure(w, 500, "Не удалось прочитать результаты")
			return
		}
		response(w, 200, rows)
	// @Summary Начать проверку файлов
	// @Description Используется только сохранённый профиль. 202 означает принятие запуска, не успешное завершение: опрашивайте /validation/status и /validation/results. Файлы с прежними размером, mtime и правилами пропускаются. Параллельный запуск запрещён.
	// @Tags Validation
	// @Produce json
	// @Security ValidationBearer
	// @Success 202 {object} MessageResponse
	// @Failure 400,401,403,409,503 {object} ErrorResponse
	// @Router /validation/scan [post]
	case endpoint == "scan" && r.Method == "POST":
		h.start(w, h.Service.Scan())
	// @Summary Запросить остановку проверки
	// @Description 202 подтверждает запрос отмены. Дождитесь running=false. Автоматическое сканирование отключается отдельно через config.auto_enabled=false после остановки.
	// @Tags Validation
	// @Produce json
	// @Security ValidationBearer
	// @Success 202 {object} MessageResponse
	// @Failure 401,403,503 {object} ErrorResponse
	// @Router /validation/cancel [post]
	case endpoint == "cancel" && r.Method == "POST":
		h.Service.Cancel()
		response(w, 202, MessageResponse{Message: "Остановка запрошена"})
	// @Summary Повторить проверку выбранного файла
	// @Description Сбрасывает кеш результата по ID из /validation/results и запускает сканирование сохранённого профиля. Другие новые или изменённые файлы также могут быть проверены. Неизвестный ID возвращает 400.
	// @Tags Validation
	// @Accept json
	// @Produce json
	// @Security ValidationBearer
	// @Param request body RetryRequest true "ID результата"
	// @Success 202 {object} MessageResponse
	// @Failure 400,401,403,409,503 {object} ErrorResponse
	// @Router /validation/retry [post]
	case endpoint == "retry" && r.Method == "POST":
		var body RetryRequest
		if !decode(w, r, &body) {
			return
		}
		h.start(w, h.Service.Retry(body.ID))
	// @Summary Проверить сохранённое SSH/SFTP-подключение
	// @Description Проверяет сохранённый профиль, не значения несохранённой формы. Ошибки отдельных папок: HTTP 200 и ok=false; общая ошибка SSH или профиля: 400. Файлы не валидируются.
	// @Tags Validation Settings
	// @Produce json
	// @Security ValidationBearer
	// @Success 200 {object} ConnectionResponse
	// @Failure 400,401,403,503 {object} ErrorResponse
	// @Router /validation/test [post]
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
		response(w, 200, ConnectionResponse{OK: ok, Folders: folders})
	// @Summary Получить наблюдаемый отпечаток SSH-сервера
	// @Description Не отправляет SSH-пароль и не сохраняет профиль. SHA256 необходимо независимо сверить с администратором перед сохранением: сетевое получение не подтверждает подлинность сервера. Если port=0, используется 22.
	// @Tags Validation Settings
	// @Accept json
	// @Produce json
	// @Security ValidationBearer
	// @Param request body FingerprintRequest true "Адрес и SSH-порт"
	// @Success 200 {object} FingerprintResponse
	// @Failure 400,401,403,503 {object} ErrorResponse
	// @Router /validation/fingerprint [post]
	case endpoint == "fingerprint" && r.Method == "POST":
		var body FingerprintRequest
		if !decode(w, r, &body) {
			return
		}
		pin, err := ProbeFingerprint(r.Context(), body.Host, body.Port)
		if err != nil {
			failure(w, 400, err.Error())
			return
		}
		response(w, 200, FingerprintResponse{Fingerprint: pin})
	// @Summary Скачать CSV по результатам текущего профиля
	// @Description По одной строке на check, фильтры UI не применяются. Результаты без checks не попадают в CSV. Ошибки возвращаются как application/json.
	// @Tags Validation
	// @Produce text/csv
	// @Security ValidationBearer
	// @Success 200 {string} string "CSV UTF-8 с заголовком"
	// @Header 200 {string} Content-Disposition "attachment; filename=validation-results.csv"
	// @Failure 401,500,503 {object} ErrorResponse
	// @Router /validation/export [get]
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
	response(w, 202, MessageResponse{Message: "Проверка запущена"})
}

// login creates a browser session without returning the supplied token.
// @Summary Войти по токену администратора
// @Description Устанавливает HttpOnly SameSite=Strict cookie validation_session на 8 часов для /api/v1/validation. Secure управляется VALIDATION_COOKIE_SECURE. Вместо сессии можно использовать Authorize с Bearer-токеном. Тело запроса ограничено 64 КиБ; межсайтовые изменяющие запросы запрещены. Перезапуск сервера инвалидирует сессии. При отключённом разделе все его маршруты возвращают 503.
// @Tags Validation Auth
// @Accept json
// @Produce json
// @Param request body SessionRequest true "Токен администратора, не токен worker"
// @Success 200 {object} SessionResponse
// @Header 200 {string} Set-Cookie "HttpOnly-cookie validation_session"
// @Failure 400,401,403,429,500,503 {object} ErrorResponse
// @Router /validation/session [post]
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
	var body SessionRequest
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
	response(w, 200, SessionResponse{Authenticated: true})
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
