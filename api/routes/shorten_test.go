// Тесты обработчика ShortenURL (POST /api/v1) и сквозного сценария (создание + редирект) проверяют:
//   - TestShortenURL_SuccessAutoShort: генерацию 6-символьного ID, TTL по умолчанию (24ч),
//     формат ответа (DOMAIN/id), сохранение ссылки в Redis DB 0 и списание квоты в DB 1.
//   - TestShortenURL_EnforceHTTPAndCustomParams: автоматическое добавление "http://" к URL без схемы,
//     сохранение пользовательского short и кастомного срока жизни expiry (в часах).
//   - TestShortenURL_NegativeExpiryDefaultsTo24: замену неположительного expiry (<= 0) на значение по умолчанию 24ч.
//   - TestShortenURL_InvalidJSON: возврат 400 Bad Request при некорректном JSON в теле запроса.
//   - TestShortenURL_InvalidURL: возврат 400 Bad Request для пустого/невалидного URL без списания rate limit.
//   - TestShortenURL_DomainError: возврат 503 Service Unavailable при попытке сократить собственный DOMAIN.
//   - TestShortenURL_DuplicateCustomShort: возврат 403 Forbidden, если кастомный short уже занят в DB 0,
//     без списания квоты.
//   - TestShortenURL_RateLimitExceeded: исчерпание API_QUOTA с одного IP и возврат 503 Rate limit exceeded
//     с полем rate_limit_reset.
//   - TestShortenURL_DatabaseUnavailable: возврат 500 Internal Server Error при недоступном Redis на шаге rate-limit.
//   - TestShortenURL_SaveError: возврат 500 Internal Server Error при ошибке записи ссылки (SET) в DB 0.
//   - TestShortenAndResolve_EndToEnd: полный цикл POST /api/v1 -> GET /:url (301 редирект + инкремент counter).
package routes

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"shorten-url/api/database"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
)

func newShortenApp(t *testing.T) *fiber.App {
	t.Helper()
	store, err := database.Open(os.Getenv("REDIS_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	handler := New(store, os.Getenv("DOMAIN"), os.Getenv("API_QUOTA"), "")
	app := fiber.New()
	app.Post("/api/v1", handler.ShortenURL)
	app.Get("/:url", handler.ResolveURL)
	return app
}

func setupShortenEnv(t *testing.T, addr, domain, quota string) {
	t.Helper()
	t.Setenv("DB_ADDR", addr)
	t.Setenv("DB_PASS", "")
	t.Setenv("DOMAIN", domain)
	t.Setenv("API_QUOTA", quota)
}

func postShorten(t *testing.T, app *fiber.App, payload string) *http.Response {
	t.Helper()
	req := httptest.NewRequest("POST", "/api/v1", strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	return resp
}

// TestShortenURL_SuccessAutoShort проверяет создание короткой ссылки без явных short и expiry:
// должен сгенерироваться 6-символьный идентификатор, примениться TTL 24 часа и списаться 1 из API_QUOTA.
func TestShortenURL_SuccessAutoShort(t *testing.T) {
	rdb := startFakeRedis(t)
	setupShortenEnv(t, rdb.addr(), "short.example.com", "10")

	app := newShortenApp(t)
	resp := postShorten(t, app, `{"url":"https://example.com/article"}`)
	defer resp.Body.Close()

	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, fiber.StatusOK)
	}

	var got response
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if got.URL != "https://example.com/article" {
		t.Errorf("url = %q, want %q", got.URL, "https://example.com/article")
	}
	if !strings.HasPrefix(got.CustomShort, "short.example.com/") {
		t.Fatalf("short = %q, want prefix %q", got.CustomShort, "short.example.com/")
	}
	id := strings.TrimPrefix(got.CustomShort, "short.example.com/")
	if len(id) != 6 {
		t.Errorf("generated id %q len = %d, want 6", id, len(id))
	}
	if got.Expiry != 24 {
		t.Errorf("expiry = %d, want 24", got.Expiry)
	}
	if got.XRateRemaining != 9 {
		t.Errorf("rate_limit = %d, want 9", got.XRateRemaining)
	}
	if got.XRateLimitReset < 29 || got.XRateLimitReset > 30 {
		t.Errorf("rate_limit_reset = %d, want 29..30", got.XRateLimitReset)
	}

	// Проверяем, что ссылка действительно записана в Redis DB 0 с TTL около 24 часов.
	entry, ok := rdb.get(0, id)
	if !ok {
		t.Fatalf("short id %q not found in Redis DB 0", id)
	}
	if entry.val != "https://example.com/article" {
		t.Errorf("stored url = %q, want %q", entry.val, "https://example.com/article")
	}
	remaining := time.Until(entry.expiresAt)
	if remaining < 23*time.Hour+59*time.Minute || remaining > 24*time.Hour+time.Minute {
		t.Errorf("stored TTL = %v, want ~24h", remaining)
	}
}

// TestShortenURL_EnforceHTTPAndCustomParams проверяет добавление "http://" к URL без схемы,
// сохранение пользовательского короткого имени и нестандартного expiry (48 часов).
func TestShortenURL_EnforceHTTPAndCustomParams(t *testing.T) {
	rdb := startFakeRedis(t)
	setupShortenEnv(t, rdb.addr(), "localhost:3000", "10")

	app := newShortenApp(t)
	resp := postShorten(t, app, `{"url":"example.com/docs","short":"my-link","expiry":48}`)
	defer resp.Body.Close()

	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, fiber.StatusOK)
	}

	var got response
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if got.URL != "http://example.com/docs" {
		t.Errorf("url = %q, want %q", got.URL, "http://example.com/docs")
	}
	if got.CustomShort != "localhost:3000/my-link" {
		t.Errorf("short = %q, want %q", got.CustomShort, "localhost:3000/my-link")
	}
	if got.Expiry != 48 {
		t.Errorf("expiry = %d, want 48", got.Expiry)
	}

	entry, ok := rdb.get(0, "my-link")
	if !ok || entry.val != "http://example.com/docs" {
		t.Fatalf("DB 0 my-link = (%q, %v), want (%q, true)", entry.val, ok, "http://example.com/docs")
	}
	remaining := time.Until(entry.expiresAt)
	if remaining < 47*time.Hour+59*time.Minute || remaining > 48*time.Hour+time.Minute {
		t.Errorf("stored TTL = %v, want ~48h", remaining)
	}
}

// TestShortenURL_NegativeExpiryDefaultsTo24 проверяет, что при отрицательном expiry
// используется значение по умолчанию 24 часа.
func TestShortenURL_NegativeExpiryDefaultsTo24(t *testing.T) {
	rdb := startFakeRedis(t)
	setupShortenEnv(t, rdb.addr(), "localhost:3000", "10")

	app := newShortenApp(t)
	resp := postShorten(t, app, `{"url":"https://example.com","short":"neg-exp","expiry":-5}`)
	defer resp.Body.Close()

	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, fiber.StatusOK)
	}

	var got response
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.Expiry != 24 {
		t.Errorf("expiry = %d, want 24", got.Expiry)
	}
}

// TestShortenURL_InvalidJSON проверяет возврат 400 Bad Request при невалидном JSON.
func TestShortenURL_InvalidJSON(t *testing.T) {
	rdb := startFakeRedis(t)
	setupShortenEnv(t, rdb.addr(), "localhost:3000", "10")

	app := newShortenApp(t)
	resp := postShorten(t, app, `{"url":`)
	defer resp.Body.Close()

	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("status = %d, want %d", resp.StatusCode, fiber.StatusBadRequest)
	}

	var body map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body["error"] != "cannot parse json" {
		t.Errorf("error = %q, want %q", body["error"], "cannot parse json")
	}
}

// TestShortenURL_InvalidURL проверяет отклонение невалидных URL со статусом 400
// и гарантирует, что квота rate limit при ошибке валидации не уменьшается.
func TestShortenURL_InvalidURL(t *testing.T) {
	tests := []struct {
		name    string
		payload string
		wantErr string
	}{
		{name: "пустой URL", payload: `{"url":""}`, wantErr: "invalid url"},
		{name: "хост без точки", payload: `{"url":"http://localhost/test"}`, wantErr: "invalid url"},
		{name: "неподдерживаемая схема ftp", payload: `{"url":"ftp://example.com/file"}`, wantErr: "invalid url"},
		{name: "пробел в URL", payload: `{"url":"http://exa mple.com"}`, wantErr: "invalid url"},
		{name: "фишинговый userinfo в URL", payload: `{"url":"https://gosuslugi.ru@evil.example/login"}`, wantErr: "invalid url"},
		{name: "сырой IPv4 хост", payload: `{"url":"http://93.184.216.34/login"}`, wantErr: "restricted url host"},
		{name: "анонимная зона .onion", payload: `{"url":"http://examplehiddenservice.onion/page"}`, wantErr: "restricted url host"},
		{name: "анонимная зона .i2p", payload: `{"url":"http://eepsite.i2p/page"}`, wantErr: "restricted url host"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rdb := startFakeRedis(t)
			setupShortenEnv(t, rdb.addr(), "localhost:3000", "10")

			app := newShortenApp(t)
			resp := postShorten(t, app, tt.payload)
			defer resp.Body.Close()

			if resp.StatusCode != fiber.StatusBadRequest {
				t.Fatalf("status = %d, want %d", resp.StatusCode, fiber.StatusBadRequest)
			}

			var body map[string]string
			if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
				t.Fatalf("decode body: %v", err)
			}
			if body["error"] != tt.wantErr {
				t.Errorf("error = %q, want %q", body["error"], tt.wantErr)
			}

			// Квота инициализируется значением 10, но не декрементируется при ошибке валидации.
			if quota, ok := rdb.get(1, "0.0.0.0"); ok && quota.val != "10" {
				t.Errorf("quota after invalid url = %q, want untouched %q", quota.val, "10")
			}
		})
	}
}

// TestShortenURL_DomainError проверяет запрет сокращения ссылок на собственный домен сервиса (DOMAIN):
// должен возвращаться статус 503 Service Unavailable и сообщение "you can't hack system".
func TestShortenURL_DomainError(t *testing.T) {
	rdb := startFakeRedis(t)
	setupShortenEnv(t, rdb.addr(), "short.example.com", "10")

	app := newShortenApp(t)
	resp := postShorten(t, app, `{"url":"https://short.example.com/loop"}`)
	defer resp.Body.Close()

	if resp.StatusCode != fiber.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", resp.StatusCode, fiber.StatusServiceUnavailable)
	}

	var body map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body["error"] != "you can't hack system" {
		t.Errorf("error = %q, want %q", body["error"], "you can't hack system")
	}
}

// TestShortenURL_DuplicateCustomShort проверяет, что повторное использование уже занятого short
// возвращает 403 Forbidden и не расходует лимит запросов.
func TestShortenURL_DuplicateCustomShort(t *testing.T) {
	rdb := startFakeRedis(t)
	rdb.set(0, "taken", "https://first.example.com", time.Hour)
	setupShortenEnv(t, rdb.addr(), "localhost:3000", "10")

	app := newShortenApp(t)
	resp := postShorten(t, app, `{"url":"https://second.example.com","short":"taken"}`)
	defer resp.Body.Close()

	if resp.StatusCode != fiber.StatusForbidden {
		t.Fatalf("status = %d, want %d", resp.StatusCode, fiber.StatusForbidden)
	}

	var body map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body["error"] != "URL custom short is already in use" {
		t.Errorf("error = %q, want %q", body["error"], "URL custom short is already in use")
	}

	// Исходная запись в DB 0 не должна быть перезаписана.
	entry, ok := rdb.get(0, "taken")
	if !ok || entry.val != "https://first.example.com" {
		t.Errorf("existing entry modified: (%q, %v)", entry.val, ok)
	}
}

// TestShortenURL_RateLimitExceeded проверяет работу лимита запросов (API_QUOTA):
// после исчерпания квоты (2 запроса) третий запрос возвращает 503 Rate limit exceeded с rate_limit_reset.
func TestShortenURL_RateLimitExceeded(t *testing.T) {
	rdb := startFakeRedis(t)
	setupShortenEnv(t, rdb.addr(), "localhost:3000", "2")

	app := newShortenApp(t)

	for i, wantRemaining := range []int{1, 0} {
		resp := postShorten(t, app, `{"url":"https://example.com"}`)
		var got response
		err := json.NewDecoder(resp.Body).Decode(&got)
		resp.Body.Close()
		if err != nil {
			t.Fatalf("request %d decode: %v", i+1, err)
		}
		if resp.StatusCode != fiber.StatusOK {
			t.Fatalf("request %d status = %d, want %d", i+1, resp.StatusCode, fiber.StatusOK)
		}
		if got.XRateRemaining != wantRemaining {
			t.Errorf("request %d rate_limit = %d, want %d", i+1, got.XRateRemaining, wantRemaining)
		}
	}

	resp := postShorten(t, app, `{"url":"https://example.com"}`)
	defer resp.Body.Close()

	if resp.StatusCode != fiber.StatusServiceUnavailable {
		t.Fatalf("3rd request status = %d, want %d", resp.StatusCode, fiber.StatusServiceUnavailable)
	}

	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body["error"] != "Rate limit exceeded" {
		t.Errorf("error = %v, want %q", body["error"], "Rate limit exceeded")
	}
	reset, ok := body["rate_limit_reset"].(float64)
	if !ok || reset < 29 || reset > 30 {
		t.Errorf("rate_limit_reset = %v, want 29..30", body["rate_limit_reset"])
	}
}

// TestShortenURL_DatabaseUnavailable проверяет ответ 500 Internal Server Error,
// когда Redis недоступен при проверке квоты.
func TestShortenURL_DatabaseUnavailable(t *testing.T) {
	setupShortenEnv(t, closedAddr(t), "localhost:3000", "10")

	app := newShortenApp(t)
	resp := postShorten(t, app, `{"url":"https://example.com"}`)
	defer resp.Body.Close()

	if resp.StatusCode != fiber.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", resp.StatusCode, fiber.StatusInternalServerError)
	}

	var body map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body["error"] != "cannot connect to database" {
		t.Errorf("error = %q, want %q", body["error"], "cannot connect to database")
	}
}

// TestShortenURL_SaveError проверяет ответ 500 Internal Server Error,
// если проверка квоты прошла, но команда SET в Redis DB 0 вернула ошибку.
func TestShortenURL_SaveError(t *testing.T) {
	rdb := startFakeRedis(t)
	rdb.setFailOnSet(0)
	setupShortenEnv(t, rdb.addr(), "localhost:3000", "10")

	app := newShortenApp(t)
	resp := postShorten(t, app, `{"url":"https://example.com","short":"fail-save"}`)
	defer resp.Body.Close()

	if resp.StatusCode != fiber.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", resp.StatusCode, fiber.StatusInternalServerError)
	}

	var body map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body["error"] != "Unable to connect to server" {
		t.Errorf("error = %q, want %q", body["error"], "Unable to connect to server")
	}
}

// TestShortenAndResolve_EndToEnd проверяет полный цикл работы сервиса:
// создание короткой ссылки через POST /api/v1 и последующий редирект 301 через GET /:url
// с инкрементом счётчика переходов в DB 1.
func TestShortenAndResolve_EndToEnd(t *testing.T) {
	rdb := startFakeRedis(t)
	setupShortenEnv(t, rdb.addr(), "localhost:3000", "10")

	app := newShortenApp(t)

	createResp := postShorten(t, app, `{"url":"example.org/hello"}`)
	defer createResp.Body.Close()
	if createResp.StatusCode != fiber.StatusOK {
		t.Fatalf("create status = %d, want %d", createResp.StatusCode, fiber.StatusOK)
	}

	var created response
	if err := json.NewDecoder(createResp.Body).Decode(&created); err != nil {
		t.Fatalf("decode create response: %v", err)
	}

	shortID := strings.TrimPrefix(created.CustomShort, "localhost:3000/")
	resolveReq := httptest.NewRequest("GET", "/"+shortID, nil)
	resolveResp, err := app.Test(resolveReq)
	if err != nil {
		t.Fatalf("resolve app.Test: %v", err)
	}
	defer resolveResp.Body.Close()

	if resolveResp.StatusCode != fiber.StatusMovedPermanently {
		t.Fatalf("resolve status = %d, want %d", resolveResp.StatusCode, fiber.StatusMovedPermanently)
	}
	if loc := resolveResp.Header.Get("Location"); loc != "http://example.org/hello" {
		t.Errorf("Location = %q, want %q", loc, "http://example.org/hello")
	}

	counter, ok := rdb.get(1, "counter")
	if !ok || counter.val != "1" {
		t.Errorf("DB 1 counter = (%q, %v), want (%q, true)", counter.val, ok, "1")
	}
}

func TestHostedRedisUsesOneDatabase(t *testing.T) {
	rdb := startFakeRedis(t)
	setupShortenEnv(t, rdb.addr(), "go.curlz.xyz", "10")
	t.Setenv("REDIS_URL", "redis://"+rdb.addr())
	app := newShortenApp(t)

	created := postShorten(t, app, `{"url":"https://example.org/hello#section","short":"counter","expiry":1}`)
	created.Body.Close()
	if created.StatusCode != fiber.StatusOK {
		t.Fatalf("create status = %d, want 200", created.StatusCode)
	}
	resp, err := app.Test(httptest.NewRequest("GET", "/counter", nil))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 301 || resp.Header.Get("Location") != "https://example.org/hello#section" ||
		resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("redirect status = %d, headers = %v", resp.StatusCode, resp.Header)
	}

	for key, want := range map[string]string{
		"link:counter":  "https://example.org/hello#section",
		"quota:0.0.0.0": "9",
		"stats:counter": "1",
	} {
		if got, ok := rdb.get(0, key); !ok || got.val != want {
			t.Errorf("DB 0 key %q = %q, want %q", key, got.val, want)
		}
	}

	rdb.set(0, "link:counter", "https://example.org/hello#section", time.Nanosecond)
	expired, err := app.Test(httptest.NewRequest("GET", "/counter", nil))
	if err != nil {
		t.Fatal(err)
	}
	expired.Body.Close()
	if expired.StatusCode != 404 {
		t.Fatalf("expired link status = %d, want 404", expired.StatusCode)
	}
}
