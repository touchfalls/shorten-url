// Тесты пакета main проверяют регистрацию HTTP-маршрутов приложения:
//   - TestSetupRoutes: проверяет, что setupRoutes привязывает POST /api/v1 к обработчику ShortenURL,
//     GET /:url к обработчику ResolveURL и отклоняет незарегистрированные методы.
package main

import (
	"io"
	"net"
	"net/http/httptest"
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
	setupRoutes(app)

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
