// Тесты пакета main проверяют регистрацию HTTP-маршрутов приложения:
//   - TestSetupRoutes: проверяет, что setupRoutes привязывает POST /api/v1 к обработчику ShortenURL,
//     GET /:url к обработчику ResolveURL и отклоняет незарегистрированные методы.
package main

import (
	"io"
	"net"
	"net/http/httptest"
	"os"
	"shorten-url/api/database"
	"shorten-url/api/routes"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
)

// closedAddr возвращает локальный TCP-адрес, на котором никто не слушает,
// чтобы гарантировать быстрый отказ подключения к Redis.
func closedAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

// TestSetupRoutes проверяет, что маршруты POST /api/v1 и GET /:url зарегистрированы
// и направляют запросы в соответствующие обработчики.
func TestSetupRoutes(t *testing.T) {
	t.Setenv("DB_ADDR", closedAddr(t))
	t.Setenv("DB_PASS", "")

	app := fiber.New()
	store, err := database.Open("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	setupRoutes(app, routes.New(store, "localhost:3000", "10", ""), "localhost:3000", "", "", false)

	t.Run("POST /api/v1 подключён к ShortenURL", func(t *testing.T) {
		req := httptest.NewRequest("POST", "/api/v1", strings.NewReader("{bad json"))
		req.Header.Set("Content-Type", "application/json")

		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("app.Test: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != fiber.StatusBadRequest {
			t.Fatalf("status = %d, want %d", resp.StatusCode, fiber.StatusBadRequest)
		}
		body, _ := io.ReadAll(resp.Body)
		if !strings.Contains(string(body), "cannot parse json") {
			t.Errorf("body = %q, want error about json parsing", string(body))
		}
	})

	t.Run("GET /:url подключён к ResolveURL", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/some-short", nil)

		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("app.Test: %v", err)
		}
		defer resp.Body.Close()

		// При недоступной БД ResolveURL возвращает 500, а не 404 от роутера Fiber.
		if resp.StatusCode != fiber.StatusInternalServerError {
			t.Fatalf("status = %d, want %d", resp.StatusCode, fiber.StatusInternalServerError)
		}
		body, _ := io.ReadAll(resp.Body)
		if !strings.Contains(string(body), "cannot connect to database") {
			t.Errorf("body = %q, want error about database connection", string(body))
		}
	})

	t.Run("незарегистрированный метод DELETE /api/v1 возвращает 405", func(t *testing.T) {
		req := httptest.NewRequest("DELETE", "/api/v1", nil)

		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("app.Test: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != fiber.StatusMethodNotAllowed {
			t.Fatalf("status = %d, want %d", resp.StatusCode, fiber.StatusMethodNotAllowed)
		}
	})
}

func TestProtectedWebsite(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("web/dist/assets", 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("web/dist/index.html", []byte("<html>Curlz</html>"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("web/dist/assets/app.js", []byte("console.log('Curlz')"), 0644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("DB_ADDR", closedAddr(t))
	store, err := database.Open("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	app := fiber.New()
	const domain = "go.curlz.xyz"
	setupRoutes(app, routes.New(store, domain, "10", "owner"), domain, "owner", "pass", true)

	for _, tt := range []struct {
		name        string
		method      string
		path        string
		auth        bool
		origin      string
		contentType string
		wantStatus  int
		wantBody    string
	}{
		{name: "private homepage", method: "GET", path: "/", wantStatus: 401},
		{name: "authenticated homepage", method: "GET", path: "/", auth: true, wantStatus: 200, wantBody: "<html>Curlz</html>"},
		{name: "public static asset", method: "GET", path: "/_curlz/assets/app.js", wantStatus: 200, wantBody: "console.log('Curlz')"},
		{name: "public health check", method: "GET", path: "/_curlz/health", wantStatus: 200},
		{name: "public redirect route", method: "GET", path: "/sample", wantStatus: 500, wantBody: "cannot connect to database"},
		{name: "private API", method: "POST", path: "/api/v1", wantStatus: 401},
		{name: "cross-origin browser", method: "POST", path: "/api/v1", auth: true, origin: "https://example.com", contentType: "application/json", wantStatus: 403},
		{name: "form submission", method: "POST", path: "/api/v1", auth: true, contentType: "text/plain", wantStatus: 415},
		{name: "same-origin JSON reaches API", method: "POST", path: "/api/v1", auth: true, origin: "https://" + domain, contentType: "application/json; charset=utf-8", wantStatus: 400, wantBody: "cannot parse json"},
		{name: "API client without Origin", method: "POST", path: "/api/v1", auth: true, contentType: "application/json", wantStatus: 400, wantBody: "cannot parse json"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.path, strings.NewReader("{bad json"))
			if tt.auth {
				req.SetBasicAuth("owner", "pass")
			}
			req.Header.Set("Origin", tt.origin)
			req.Header.Set("Content-Type", tt.contentType)
			resp, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tt.wantStatus {
				t.Errorf("status = %d, want %d", resp.StatusCode, tt.wantStatus)
			}
			if tt.wantStatus == 401 && resp.Header.Get("WWW-Authenticate") == "" {
				t.Error("missing authentication challenge")
			}
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(body), tt.wantBody) {
				t.Errorf("body = %q, want %q", body, tt.wantBody)
			}
		})
	}
}
