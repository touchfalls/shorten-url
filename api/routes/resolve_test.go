// Тесты обработчика ResolveURL (GET /:url) проверяют переход по короткой ссылке:
//   - TestResolveURL_Success: найденная в Redis DB 0 ссылка возвращает редирект 301 Moved Permanently
//     с заголовком Location на исходный URL и инкрементирует счётчик "counter" в Redis DB 1 при каждом переходе.
//   - TestResolveURL_NotFound: отсутствующий в БД короткий код возвращает 404 Not Found
//     с JSON-ошибкой "short not found in the database" и не изменяет счётчик переходов.
//   - TestResolveURL_DatabaseError: при недоступном Redis возвращается 500 Internal Server Error
//     с JSON-ошибкой "cannot connect to database".
package routes

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
)

// TestResolveURL_Success проверяет успешный редирект 301 на сохранённый URL
// и увеличение счётчика переходов "counter" в Redis DB 1.
func TestResolveURL_Success(t *testing.T) {
	rdb := startFakeRedis(t)
	rdb.set(0, "go-doc", "https://go.dev/doc/", time.Hour)

	t.Setenv("DB_ADDR", rdb.addr())
	t.Setenv("DB_PASS", "")

	app := newShortenApp(t)

	for i := 1; i <= 2; i++ {
		req := httptest.NewRequest("GET", "/go-doc", nil)
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("request %d: app.Test: %v", i, err)
		}
		resp.Body.Close()

		if resp.StatusCode != fiber.StatusMovedPermanently {
			t.Fatalf("request %d: status = %d, want %d", i, resp.StatusCode, fiber.StatusMovedPermanently)
		}
		if loc := resp.Header.Get("Location"); loc != "https://go.dev/doc/" {
			t.Errorf("request %d: Location = %q, want %q", i, loc, "https://go.dev/doc/")
		}
	}

	counter, ok := rdb.get(1, "counter")
	if !ok || counter.val != "2" {
		t.Errorf("DB 1 counter = (%q, %v), want (%q, true)", counter.val, ok, "2")
	}
}

// TestResolveURL_NotFound проверяет, что несуществующая короткая ссылка возвращает 404
// и не увеличивает счётчик "counter".
func TestResolveURL_NotFound(t *testing.T) {
	rdb := startFakeRedis(t)
	t.Setenv("DB_ADDR", rdb.addr())
	t.Setenv("DB_PASS", "")

	app := newShortenApp(t)
	req := httptest.NewRequest("GET", "/missing", nil)
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != fiber.StatusNotFound {
		t.Fatalf("status = %d, want %d", resp.StatusCode, fiber.StatusNotFound)
	}

	var body map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body["error"] != "short not found in the database" {
		t.Errorf("error = %q, want %q", body["error"], "short not found in the database")
	}

	if _, ok := rdb.get(1, "counter"); ok {
		t.Errorf("counter should not be created on 404")
	}

	htmlReq := httptest.NewRequest("GET", "/missing", nil)
	htmlReq.Header.Set("Accept", "text/html,application/xhtml+xml")
	htmlResp, err := app.Test(htmlReq)
	if err != nil {
		t.Fatalf("html app.Test: %v", err)
	}
	defer htmlResp.Body.Close()
	if htmlResp.StatusCode != fiber.StatusNotFound {
		t.Fatalf("html status = %d, want 404", htmlResp.StatusCode)
	}
	if ct := htmlResp.Header.Get("Content-Type"); ct != fiber.MIMETextHTMLCharsetUTF8 {
		t.Errorf("Content-Type = %q, want %q", ct, fiber.MIMETextHTMLCharsetUTF8)
	}
}

// TestResolveURL_DatabaseError проверяет, что при отказе подключения к Redis
// обработчик возвращает 500 Internal Server Error.
func TestResolveURL_DatabaseError(t *testing.T) {
	t.Setenv("DB_ADDR", closedAddr(t))
	t.Setenv("DB_PASS", "")

	app := newShortenApp(t)
	req := httptest.NewRequest("GET", "/anything", nil)
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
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
