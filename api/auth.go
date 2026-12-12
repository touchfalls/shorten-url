package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"mime"
	"strings"
	"sync"
	"time"

	"shorten-url/api/database"

	"github.com/gofiber/fiber/v3"
)

const adminCookieName = "curly_admin"

type authLimiter struct {
	mu      sync.Mutex
	salt    [16]byte
	window  time.Duration
	limit   int
	entries map[string]authBucket
}

type authBucket struct {
	count int
	reset time.Time
}

func newAuthLimiter(limit int, window time.Duration) *authLimiter {
	var salt [16]byte
	_, _ = rand.Read(salt[:])
	return &authLimiter{
		salt:    salt,
		window:  window,
		limit:   limit,
		entries: make(map[string]authBucket),
	}
}

func (l *authLimiter) allow(client string) bool {
	now := time.Now()
	h := sha256.New()
	_, _ = h.Write(l.salt[:])
	_, _ = h.Write([]byte(client))
	key := hex.EncodeToString(h.Sum(nil))

	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.entries) > 1024 {
		for k, v := range l.entries {
			if now.After(v.reset) {
				delete(l.entries, k)
			}
		}
	}
	bucket := l.entries[key]
	if now.After(bucket.reset) {
		bucket = authBucket{reset: now.Add(l.window)}
	}
	if bucket.count >= l.limit {
		l.entries[key] = bucket
		return false
	}
	bucket.count++
	l.entries[key] = bucket
	return true
}

func defaultOrigin(domain string) string {
	if domain == "localhost" || strings.HasPrefix(domain, "localhost:") || strings.HasPrefix(domain, "127.0.0.1:") {
		return "http://" + domain
	}
	return "https://" + domain
}

func requireSameOrigin(allowedOrigin string) fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(fiber.HeaderCacheControl, "no-store")
		switch c.Method() {
		case fiber.MethodGet, fiber.MethodHead, fiber.MethodOptions:
			return c.Next()
		}
		if site := c.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "cross-site request blocked"})
		}
		if origin := c.Get(fiber.HeaderOrigin); origin != "" && origin != allowedOrigin {
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "invalid origin"})
		}
		return c.Next()
	}
}

func verifyAdminPassword(candidate, expected string) bool {
	expected = strings.TrimSpace(expected)
	if expected == "" || candidate == "" {
		return false
	}
	gotSum := sha256.Sum256([]byte(candidate))
	wantSum := sha256.Sum256([]byte(expected))
	return subtle.ConstantTimeCompare(gotSum[:], wantSum[:]) == 1
}

func readAdminToken(c fiber.Ctx) string {
	if token := strings.TrimSpace(c.Cookies(adminCookieName)); token != "" {
		return token
	}
	parts := strings.Fields(c.Get(fiber.HeaderAuthorization))
	if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
		return parts[1]
	}
	return ""
}

func setAdminCookie(c fiber.Ctx, token string, secure bool) {
	c.Cookie(&fiber.Cookie{
		Name:     adminCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   int(database.AdminSessionDuration / time.Second),
		HTTPOnly: true,
		Secure:   secure,
		SameSite: fiber.CookieSameSiteStrictMode,
	})
}

func clearAdminCookie(c fiber.Ctx, secure bool) {
	c.Cookie(&fiber.Cookie{
		Name:     adminCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
		HTTPOnly: true,
		Secure:   secure,
		SameSite: fiber.CookieSameSiteStrictMode,
	})
}

func requireAdminSession(adminPassword string, verify func(context.Context, string) error) fiber.Handler {
	enabled := strings.TrimSpace(adminPassword) != ""
	return func(c fiber.Ctx) error {
		c.Set(fiber.HeaderCacheControl, "no-store")
		if !enabled {
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "admin panel disabled"})
		}
		token := readAdminToken(c)
		if token == "" || len(token) > 256 {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "admin sign in required"})
		}
		ctx, cancel := context.WithTimeout(c.Context(), 5*time.Second)
		defer cancel()
		if err := verify(ctx, token); err != nil {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "invalid admin session"})
		}
		return c.Next()
	}
}

func parseAdminPasswordBody(c fiber.Ctx) (string, *fiber.Error) {
	contentType, _, err := mime.ParseMediaType(c.Get(fiber.HeaderContentType))
	if err != nil || contentType != fiber.MIMEApplicationJSON {
		return "", fiber.NewError(fiber.StatusUnsupportedMediaType, "expected application/json")
	}
	var body struct {
		Password string `json:"password"`
	}
	if err := c.Bind().Body(&body); err != nil {
		return "", fiber.NewError(fiber.StatusBadRequest, "cannot parse json")
	}
	return body.Password, nil
}
