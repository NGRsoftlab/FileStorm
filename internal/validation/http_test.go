package validation

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAuthenticationSecretsAndCSRF(t *testing.T) {
	s, _, _ := setupService(t)
	token := strings.Repeat("test", 10)
	handler := NewHTTP(s, token, false)
	call := func(method, path, body string, cookie *http.Cookie, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://localhost/api/v1/validation/"+path, strings.NewReader(body))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := call("GET", "config", "", nil, ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := call("POST", "session", `{"token":"bad"}`, nil, ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := call("POST", "session", `{"token":"`+token+`"}`, nil, "https://evil.example"); w.Code != 403 {
		t.Fatal(w.Code)
	}
	w := call("POST", "session", `{"token":"`+token+`"}`, nil, "http://localhost")
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatal("unsafe session cookie")
	}
	cookie := cookies[0]
	w = call("GET", "config", "", cookie, "")
	if w.Code != 200 || strings.Contains(w.Body.String(), "private-password") {
		t.Fatal("config leaked or failed")
	}
	var config Config
	if err := json.Unmarshal(w.Body.Bytes(), &config); err != nil {
		t.Fatal(err)
	}
	if !config.HasPassword || config.Password != "" {
		t.Fatal(config)
	}
	if w := call("POST", "scan", "{}", cookie, "https://evil.example"); w.Code != 403 {
		t.Fatal("CSRF accepted")
	}
	if w := call("POST", "session", `{"token":"`+token+`"} {}`, nil, ""); w.Code != 400 {
		t.Fatal("multiple JSON objects accepted")
	}
	if w := call("GET", "results", "", cookie, ""); w.Code != 200 || w.Body.String() != "[]\n" {
		t.Fatal(w.Code, w.Body.String())
	}
}
func TestCSVEscapesFormulas(t *testing.T) {
	for _, s := range []string{"=HYPERLINK(x)", " \t+cmd", "@SUM(x)", "-1"} {
		if !strings.HasPrefix(csvSafe(s), "'") {
			t.Fatal(s)
		}
	}
	if csvSafe("file.pdf") != "file.pdf" {
		t.Fatal("ordinary filename changed")
	}
}
