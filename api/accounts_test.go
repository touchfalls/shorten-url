package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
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

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/gofiber/fiber/v3"
	"github.com/jackc/pgx/v5/pgxpool"
)

func sessionVerifier(t *testing.T, origin string) (fiber.Handler, func(string, string, string, time.Time) string) {
	t.Helper()
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: private}, nil)
	if err != nil {
		t.Fatal(err)
	}
	issuer := "https://clerk.example.test"
	verifier := oidc.NewVerifier(issuer, &oidc.StaticKeySet{PublicKeys: []crypto.PublicKey{&private.PublicKey}},
		&oidc.Config{SkipClientIDCheck: true})
	return requireSession(verifier, origin), func(owner, authorizedParty, status string, expiry time.Time) string {
		t.Helper()
		token, err := jwt.Signed(signer).Claims(map[string]any{
			"iss": issuer, "sub": owner, "azp": authorizedParty, "sid": "sess_test", "sts": status, "exp": expiry.Unix(),
		}).Serialize()
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
}

func accountRequest(t *testing.T, app *fiber.App, method, path, token, body string) *http.Response {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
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

func TestAccountSessionChecks(t *testing.T) {
	const origin = "https://go.curlz.xyz"
	auth, token := sessionVerifier(t, origin)
	app := fiber.New()
	app.Get("/account", auth, func(c fiber.Ctx) error { return c.SendStatus(200) })

	validUntil := time.Now().Add(time.Minute)
	for _, test := range []struct {
		name, token string
		want        int
	}{
		{"missing", "", 401},
		{"invalid", "invalid", 401},
		{"other origin", token("user-a", "https://example.com", "active", validUntil), 401},
		{"pending account", token("user-a", origin, "pending", validUntil), 401},
		{"expired", token("user-a", origin, "active", time.Now().Add(-time.Minute)), 401},
		{"valid", token("user-a", origin, "active", validUntil), 200},
	} {
		t.Run(test.name, func(t *testing.T) {
			res := accountRequest(t, app, "GET", "/account", test.token, "")
			if res.StatusCode != test.want {
				t.Errorf("status = %d, want %d", res.StatusCode, test.want)
			}
		})
	}
}

func TestClerkIssuer(t *testing.T) {
	key := "pk_test_" + base64.RawStdEncoding.EncodeToString([]byte("curly.clerk.accounts.dev$"))
	issuer, err := clerkIssuer(key)
	if err != nil || issuer != "https://curly.clerk.accounts.dev" {
		t.Fatalf("issuer = %q, err = %v", issuer, err)
	}
	if _, err := clerkIssuer("sk_test_not_a_publishable_key"); err == nil {
		t.Fatal("expected secret key to be rejected")
	}
}

func TestAdminAccess(t *testing.T) {
	const origin = "https://go.curlz.xyz"
	auth, token := sessionVerifier(t, origin)
	app := fiber.New()
	setupAccounts(app, routes.NewAccountHandler(nil, "go.curlz.xyz", 1), "pk_test_example", "  admin\n", auth)
	expiry := time.Now().Add(time.Minute)
	adminToken := token("admin", origin, "active", expiry)
	for _, test := range []struct {
		name, token string
		want        int
	}{
		{"anonymous", "", 401},
		{"other user", token("other", origin, "active", expiry), 403},
		{"admin", adminToken, 204},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, path := range []string{"/api/v1/admin/access", "/api/v1/admin/links"} {
				if test.want == 204 && path != "/api/v1/admin/access" {
					continue
				}
				res := accountRequest(t, app, "GET", path, test.token, "")
				if res.StatusCode != test.want {
					t.Errorf("%s: status = %d, want %d", path, res.StatusCode, test.want)
				}
			}
			if test.want != 204 {
				res := accountRequest(t, app, "POST", "/api/v1/admin/links/1/block", test.token, "")
				if res.StatusCode != test.want {
					t.Errorf("moderation: status = %d, want %d", res.StatusCode, test.want)
				}
			}
		})
	}

	for _, bad := range []struct {
		method, path string
		want         int
	}{
		{"GET", "/api/v1/admin/links?before=0", 400},
		{"GET", "/api/v1/admin/links?status=unknown", 400},
		{"POST", "/api/v1/admin/links/0/block", 400},
		{"POST", "/api/v1/admin/links/1/delete", 404},
	} {
		res := accountRequest(t, app, bad.method, bad.path, adminToken, "")
		if res.StatusCode != bad.want {
			t.Errorf("%s %s: status = %d, want %d", bad.method, bad.path, res.StatusCode, bad.want)
		}
	}

	disabledApp := fiber.New()
	setupAccounts(disabledApp, routes.NewAccountHandler(nil, "go.curlz.xyz", 1), "pk_test_example", "   ", auth)
	if res := accountRequest(t, disabledApp, "GET", "/api/v1/admin/access", adminToken, ""); res.StatusCode != 403 {
		t.Errorf("disabled admin status = %d, want 403", res.StatusCode)
	}
}

func TestAccountLinksPostgreSQL(t *testing.T) {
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
	auth, token := sessionVerifier(t, origin)
	app := fiber.New()
	setupAccounts(app, routes.NewAccountHandler(store, "go.curlz.xyz", 1), "pk_test_example", "admin", auth)
	alias := "test-" + uuid.New().String()[:8]
	owner := "owner-" + alias
	expiry := time.Now().Add(time.Minute)
	first := token(owner, origin, "active", expiry)
	second := token("other-"+alias, origin, "active", expiry)
	admin := token("admin", origin, "active", expiry)
	target := "https://example.org/article"
	payload := `{"url":"` + target + `","short":"` + alias + `","expiry":1}`

	expectStatus := func(want int, method, path, bearer, body string) *http.Response {
		t.Helper()
		res := accountRequest(t, app, method, path, bearer, body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: status = %d, want %d", method, path, res.StatusCode, want)
		}
		return res
	}
	dashboard := func(bearer string) database.Dashboard {
		t.Helper()
		res := expectStatus(200, "GET", "/api/v1/links", bearer, "")
		var report database.Dashboard
		if err := json.UnmarshalRead(res.Body, &report); err != nil {
			t.Fatal(err)
		}
		return report
	}

	expectStatus(401, "GET", "/api/v1/links", "", "")
	expectStatus(401, "POST", "/api/v1", "", payload)
	expectStatus(200, "POST", "/api/v1", first, payload)
	expectStatus(429, "POST", "/api/v1", first, `{"url":"https://example.org"}`)
	expectStatus(403, "POST", "/api/v1", second, payload)
	expectStatus(200, "GET", "/_curlz/config", "", "")

	redirect := expectStatus(301, "GET", "/"+alias, "", "")
	if redirect.Header.Get("Location") != target || redirect.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected redirect headers: %v", redirect.Header)
	}
	expectStatus(301, "HEAD", "/"+alias, "", "")
	if got := dashboard(second); got.Total != 0 || len(got.Links) != 0 {
		t.Fatalf("other account sees another owner's link: %+v", got)
	}
	if got := dashboard(first); got.Total != 1 || got.Active != 1 || got.Clicks != 1 ||
		len(got.Links) != 1 || got.Links[0].Clicks != 1 {
		t.Fatalf("unexpected active link stats: %+v", got)
	}
	linkID := dashboard(first).Links[0].ID
	path := "/api/v1/admin/links/" + strconv.FormatInt(linkID, 10)
	adminLinks := func(query string) database.Dashboard {
		t.Helper()
		res := expectStatus(200, "GET", "/api/v1/admin/links"+query, admin, "")
		var moderation database.Dashboard
		if err := json.UnmarshalRead(res.Body, &moderation); err != nil {
			t.Fatal(err)
		}
		return moderation
	}
	if moderation := adminLinks("?q=" + owner); moderation.Total < 1 || moderation.Active < 1 ||
		len(moderation.Links) != 1 || moderation.Links[0].OwnerID != owner || moderation.Links[0].ID != linkID {
		t.Fatalf("unexpected moderation list: %+v", moderation)
	}
	expectStatus(403, "POST", path+"/block", second, "")
	expectStatus(204, "POST", path+"/block", admin, "")
	expectStatus(404, "GET", "/"+alias, "", "")
	if got := dashboard(first); got.Active != 0 || !got.Links[0].Blocked {
		t.Fatal("blocked link must be marked in history")
	}
	if moderation := adminLinks("?status=blocked&q=" + alias); moderation.Blocked < 1 || len(moderation.Links) != 1 {
		t.Fatalf("blocked link missing from filtered moderation list: %+v", moderation)
	}
	if moderation := adminLinks("?status=active&q=" + alias); len(moderation.Links) != 0 {
		t.Fatalf("blocked link should not appear in active moderation filter: %+v", moderation)
	}
	expectStatus(204, "POST", path+"/restore", admin, "")
	expectStatus(301, "HEAD", "/"+alias, "", "")
	if _, err := pool.Exec(t.Context(), "UPDATE curly_links SET expires_at = now() WHERE owner_id = $1", owner); err != nil {
		t.Fatal(err)
	}
	expectStatus(404, "GET", "/"+alias, "", "")
	expectStatus(200, "POST", "/api/v1", second, payload)
	if got := dashboard(first); got.Total != 1 || got.Active != 0 || got.Clicks != 1 ||
		len(got.Links) != 1 || got.Links[0].Active {
		t.Fatalf("expired link history was not preserved: %+v", got)
	}
	if got := dashboard(second); got.Total != 1 || got.Clicks != 0 {
		t.Fatalf("new alias owner should have a separate count: %+v", got)
	}
}
