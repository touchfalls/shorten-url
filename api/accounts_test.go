package main

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
	"uuid"

	"shorten-url/api/database"
	"shorten-url/api/routes"

	"github.com/gofiber/fiber/v3"
	"github.com/jackc/pgx/v5/pgxpool"
)

func fakeAdminVerifier(validToken string) fiber.Handler {
	return requireAdminSession("secret-admin-pass", func(_ context.Context, token string) error {
		if token != validToken {
			return database.ErrSessionMissing
		}
		return nil
	})
}

func testRequest(t *testing.T, app *fiber.App, method, path, adminCookie, origin, body string) *http.Response {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if adminCookie != "" {
		req.AddCookie(&http.Cookie{Name: adminCookieName, Value: adminCookie})
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	response, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = response.Body.Close() })
	return response
}

func TestAdminAuthAndOriginChecks(t *testing.T) {
	const origin = "https://go.curlz.xyz"
	app := fiber.New()
	setupAnonymousStore(
		app,
		nil,
		routes.NewAccountHandler(nil, "go.curlz.xyz", 1, ""),
		siteConfig{SelfDisable: true, AdminEnabled: true, ContactEmail: "abuse@example.ru"},
		origin,
		"secret-admin-pass",
		"",
		fakeAdminVerifier("valid-admin-cookie"),
	)

	for _, test := range []struct {
		name, method, path, cookie, origin, body string
		want                                     int
	}{
		{"anonymous admin access", "GET", "/api/v1/admin/access", "", "", "", 401},
		{"wrong admin cookie", "GET", "/api/v1/admin/access", "bad", "", "", 401},
		{"valid admin cookie", "GET", "/api/v1/admin/access", "valid-admin-cookie", "", "", 204},
		{"wrong admin password", "POST", "/api/v1/admin/login", "", origin, `{"password":"wrong"}`, 401},
		{"cross-origin admin login blocked", "POST", "/api/v1/admin/login", "", "https://evil.example", `{"password":"secret-admin-pass"}`, 403},
		{"cross-origin shorten blocked", "POST", "/api/v1", "", "https://evil.example", `{"url":"https://example.org"}`, 403},
		{"cross-origin disable blocked", "POST", "/api/v1/links/1/disable", "", "https://evil.example", `{"token":"abc"}`, 403},
		{"invalid disable link id", "POST", "/api/v1/links/0/disable", "", origin, `{"token":"abc"}`, 400},
		{"missing disable token", "POST", "/api/v1/links/1/disable", "", origin, `{"token":""}`, 400},
		{"invalid moderation cursor", "GET", "/api/v1/admin/links?before=0", "valid-admin-cookie", origin, "", 400},
		{"invalid moderation status", "GET", "/api/v1/admin/links?status=unknown", "valid-admin-cookie", origin, "", 400},
		{"invalid moderation id", "POST", "/api/v1/admin/links/0/block", "valid-admin-cookie", origin, "", 400},
		{"unknown moderation action", "POST", "/api/v1/admin/links/1/delete", "valid-admin-cookie", origin, "", 404},
	} {
		t.Run(test.name, func(t *testing.T) {
			res := testRequest(t, app, test.method, test.path, test.cookie, test.origin, test.body)
			if res.StatusCode != test.want {
				t.Errorf("status = %d, want %d", res.StatusCode, test.want)
			}
		})
	}

	crossSiteReq := httptest.NewRequest("POST", "/api/v1/admin/logout", nil)
	crossSiteReq.Header.Set("Sec-Fetch-Site", "cross-site")
	crossSiteRes, err := app.Test(crossSiteReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = crossSiteRes.Body.Close()
	if crossSiteRes.StatusCode != 403 {
		t.Fatalf("Sec-Fetch-Site cross-site status = %d, want 403", crossSiteRes.StatusCode)
	}

	disabledApp := fiber.New()
	setupAnonymousStore(
		disabledApp,
		nil,
		routes.NewAccountHandler(nil, "go.curlz.xyz", 1, ""),
		siteConfig{SelfDisable: true, AdminEnabled: false},
		origin,
		"   ",
		"",
		requireAdminSession("   ", nil),
	)
	if res := testRequest(t, disabledApp, "GET", "/api/v1/admin/access", "valid-admin-cookie", origin, ""); res.StatusCode != 403 {
		t.Errorf("disabled admin access status = %d, want 403", res.StatusCode)
	}
	if res := testRequest(t, disabledApp, "POST", "/api/v1/admin/login", "", origin, `{"password":"any"}`); res.StatusCode != 403 {
		t.Errorf("disabled admin login status = %d, want 403", res.StatusCode)
	}
}

func TestAnonymousQuotaRefund(t *testing.T) {
	limiter := routes.NewQuotaLimiter(1, 30*time.Minute)
	rem, _, ok := limiter.Reserve("203.0.113.10")
	if !ok || rem != 0 {
		t.Fatalf("first reserve = (%d, %v), want (0, true)", rem, ok)
	}
	if _, _, ok := limiter.Reserve("203.0.113.10"); ok {
		t.Fatal("second reserve should exceed quota")
	}
	rem, _ = limiter.Refund("203.0.113.10")
	if rem != 1 {
		t.Fatalf("remaining after refund = %d, want 1", rem)
	}
	if rem, _, ok := limiter.Reserve("203.0.113.10"); !ok || rem != 0 {
		t.Fatalf("reserve after refund = (%d, %v), want (0, true)", rem, ok)
	}
}

func TestAuthRateLimiter(t *testing.T) {
	limiter := newAuthLimiter(3, 10*time.Minute)
	for i := range 3 {
		if !limiter.allow("203.0.113.10") {
			t.Fatalf("attempt %d unexpectedly blocked", i+1)
		}
	}
	if limiter.allow("203.0.113.10") {
		t.Fatal("4th attempt should be rate-limited")
	}
	if !limiter.allow("203.0.113.11") {
		t.Fatal("distinct client should have its own bucket")
	}
}

func TestAnonymousLinksPostgreSQL(t *testing.T) {
	dsn := os.Getenv("CURLY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set CURLY_TEST_DATABASE_URL to an isolated PostgreSQL database")
	}

	store, err := database.OpenAccounts(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	const origin = "https://go.curlz.xyz"
	const adminPass = "super-secret-admin-password"
	alias := "test-" + uuid.New().String()[:8]

	app := fiber.New()
	setupAnonymousStore(
		app,
		store,
		routes.NewAccountHandler(store, "go.curlz.xyz", 1, ""),
		siteConfig{SelfDisable: true, AdminEnabled: true, ContactEmail: "abuse@example.ru"},
		origin,
		adminPass,
		"",
		requireAdminSession(adminPass, store.VerifyAdminSession),
	)

	expectStatus := func(want int, method, path, cookie, body string) *http.Response {
		t.Helper()
		res := testRequest(t, app, method, path, cookie, origin, body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: status = %d, want %d", method, path, res.StatusCode, want)
		}
		return res
	}

	loginRes := expectStatus(204, "POST", "/api/v1/admin/login", "", `{"password":"`+adminPass+`"}`)
	var adminCookie string
	for _, c := range loginRes.Cookies() {
		if c.Name == adminCookieName && c.Value != "" {
			adminCookie = c.Value
		}
	}
	if adminCookie == "" {
		t.Fatal("missing admin session cookie")
	}

	target := "https://example.org/article"
	payload := `{"url":"` + target + `","short":"` + alias + `","expiry":1}`

	createRes := expectStatus(200, "POST", "/api/v1", "", payload)
	if len(createRes.Cookies()) != 0 {
		t.Fatalf("anonymous shorten must not set cookies, got %v", createRes.Cookies())
	}
	var created struct {
		ID          int64  `json:"id"`
		ManageToken string `json:"manage_token"`
	}
	if err := json.UnmarshalRead(createRes.Body, &created); err != nil {
		t.Fatal(err)
	}
	if created.ID <= 0 || created.ManageToken == "" {
		t.Fatalf("unexpected created response: %+v", created)
	}
	expectStatus(429, "POST", "/api/v1", "", `{"url":"https://example.org"}`)

	redirect := expectStatus(301, "GET", "/"+alias, "", "")
	if redirect.Header.Get("Location") != target || redirect.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected redirect headers: %v", redirect.Header)
	}

	linkID := strconv.FormatInt(created.ID, 10)
	adminLinks := func(query string) database.Dashboard {
		t.Helper()
		res := expectStatus(200, "GET", "/api/v1/admin/links"+query, adminCookie, "")
		var moderation database.Dashboard
		if err := json.UnmarshalRead(res.Body, &moderation); err != nil {
			t.Fatal(err)
		}
		return moderation
	}
	if mod := adminLinks("?q=" + alias); mod.Total < 1 || mod.Active < 1 || len(mod.Links) != 1 || mod.Links[0].Clicks != 1 {
		t.Fatalf("unexpected moderation list: %+v", mod)
	}

	// Admin blocks link -> redirect stops and creator cannot self-disable a blocked link.
	expectStatus(204, "POST", "/api/v1/admin/links/"+linkID+"/block", adminCookie, "")
	expectStatus(404, "GET", "/"+alias, "", "")
	expectStatus(404, "POST", "/api/v1/links/"+linkID+"/disable", "", `{"token":"`+created.ManageToken+`"}`)
	expectStatus(204, "POST", "/api/v1/admin/links/"+linkID+"/restore", adminCookie, "")
	expectStatus(301, "HEAD", "/"+alias, "", "")

	// Wrong token rejected; valid manage_token disables link, frees alias, and refunds quota.
	expectStatus(404, "POST", "/api/v1/links/"+linkID+"/disable", "", `{"token":"wrong-token"}`)
	disableRes := expectStatus(200, "POST", "/api/v1/links/"+linkID+"/disable", "", `{"token":"`+created.ManageToken+`"}`)
	var quotaState struct {
		RateLimit int `json:"rate_limit"`
	}
	if err := json.UnmarshalRead(disableRes.Body, &quotaState); err != nil {
		t.Fatal(err)
	}
	if quotaState.RateLimit != 1 {
		t.Fatalf("expected refunded rate_limit = 1, got %d", quotaState.RateLimit)
	}
	expectStatus(404, "GET", "/"+alias, "", "")
	expectStatus(200, "POST", "/api/v1", "", payload)

	expectStatus(204, "POST", "/api/v1/admin/logout", adminCookie, "")
	expectStatus(401, "GET", "/api/v1/admin/access", adminCookie, "")

	_, _ = pool.Exec(t.Context(), "DELETE FROM curly_links WHERE alias = $1", alias)
}
