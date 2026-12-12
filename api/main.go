package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"mime"
	"net/url"
	"os"
	"shorten-url/api/database"
	"shorten-url/api/routes"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/basicauth"
	"github.com/gofiber/fiber/v3/middleware/logger"
	"github.com/gofiber/fiber/v3/middleware/static"
	"github.com/joho/godotenv"
)

type siteConfig struct {
	AdminEnabled bool   `json:"admin_enabled"`
	SelfDisable  bool   `json:"self_disable"`
	OperatorName string `json:"operator_name,omitempty"`
	ContactEmail string `json:"contact_email,omitempty"`
}

func loadSiteConfig(selfDisable, adminEnabled bool) siteConfig {
	return siteConfig{
		AdminEnabled: adminEnabled,
		SelfDisable:  selfDisable,
		OperatorName: strings.TrimSpace(os.Getenv("CURLY_OPERATOR_NAME")),
		ContactEmail: strings.TrimSpace(os.Getenv("CURLY_CONTACT_EMAIL")),
	}
}

func home(c fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.SendFile("web/dist/index.html")
}

func setupShell(app *fiber.App, cfg siteConfig) {
	app.Get("/_curlz/config", func(c fiber.Ctx) error {
		c.Set(fiber.HeaderCacheControl, "no-store")
		return c.JSON(cfg)
	})
	app.Get("/_curlz/health", func(c fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) })
	app.Get("/_curlz/assets/*", static.New("web/dist/assets"))
}

func setupRoutes(app *fiber.App, handler routes.Handler, domain, user, password string, hosted bool) {
	setupShell(app, loadSiteConfig(false, false))
	if user == "" {
		app.Get("/", home)
		app.Post("/api/v1", handler.ShortenURL)
	} else {
		digest := sha256.Sum256([]byte(password))
		auth := basicauth.New(basicauth.Config{
			Realm: "curly",
			Users: map[string]string{user: hex.EncodeToString(digest[:])},
		})
		app.Get("/", auth, home)
		app.Post("/api/v1", auth, func(c fiber.Ctx) error {
			c.Set(fiber.HeaderCacheControl, "no-store")
			origin := c.Get(fiber.HeaderOrigin)
			if origin != "" && origin != "https://"+domain && (hosted || origin != "http://"+domain) {
				return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "invalid origin"})
			}
			contentType, _, err := mime.ParseMediaType(c.Get(fiber.HeaderContentType))
			if err != nil || contentType != fiber.MIMEApplicationJSON {
				return c.Status(fiber.StatusUnsupportedMediaType).JSON(fiber.Map{"error": "expected application/json"})
			}
			return handler.ShortenURL(c)
		})
	}

	app.Get("/:url", handler.ResolveURL)
}

func setupAnonymousStore(app *fiber.App, store *database.Accounts, handler routes.AccountHandler, cfg siteConfig, origin, adminPassword, proxyHeader string, adminAuth fiber.Handler) {
	setupShell(app, cfg)
	secureCookie := strings.HasPrefix(origin, "https://")
	sameOrigin := requireSameOrigin(origin)
	loginLimiter := newAuthLimiter(5, 15*time.Minute)

	app.Get("/", home)
	app.Get("/_curlz/admin", home)

	// Anonymous link creation and token-authenticated self-disable (no user accounts or cookies).
	app.Post("/api/v1", sameOrigin, handler.ShortenURL)
	app.Post("/api/v1/links/:id/disable", sameOrigin, handler.DisableLink)

	// Private owner-only admin moderation endpoints.
	app.Post("/api/v1/admin/login", sameOrigin, func(c fiber.Ctx) error {
		if strings.TrimSpace(adminPassword) == "" {
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "admin panel disabled"})
		}
		if !loginLimiter.allow(routes.ClientKey(c, proxyHeader)) {
			return c.Status(fiber.StatusTooManyRequests).JSON(fiber.Map{"error": "too many login attempts"})
		}
		password, parseErr := parseAdminPasswordBody(c)
		if parseErr != nil {
			return c.Status(parseErr.Code).JSON(fiber.Map{"error": parseErr.Message})
		}
		if !verifyAdminPassword(password, adminPassword) {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "invalid password"})
		}
		if store == nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Unable to connect to server"})
		}
		ctx, cancel := context.WithTimeout(c.Context(), 8*time.Second)
		defer cancel()
		token, err := store.CreateAdminSession(ctx)
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Unable to connect to server"})
		}
		setAdminCookie(c, token, secureCookie)
		return c.SendStatus(fiber.StatusNoContent)
	})

	app.Post("/api/v1/admin/logout", sameOrigin, func(c fiber.Ctx) error {
		if store != nil {
			ctx, cancel := context.WithTimeout(c.Context(), 5*time.Second)
			_ = store.DeleteAdminSession(ctx, readAdminToken(c))
			cancel()
		}
		clearAdminCookie(c, secureCookie)
		return c.SendStatus(fiber.StatusNoContent)
	})

	app.Get("/api/v1/admin/access", adminAuth, func(c fiber.Ctx) error { return c.SendStatus(fiber.StatusNoContent) })
	app.Get("/api/v1/admin/links", adminAuth, handler.ModerationLinks)
	app.Post("/api/v1/admin/links/:id/:action", sameOrigin, adminAuth, handler.ModerateLink)
	app.Get("/:url", handler.ResolveURL)
}

func run() error {
	_ = godotenv.Load()
	domain := cmp.Or(os.Getenv("DOMAIN"), "localhost:3000")
	quota := cmp.Or(os.Getenv("API_QUOTA"), "10")
	count, err := strconv.Atoi(quota)
	if err != nil || count <= 0 {
		return errors.New("API_QUOTA must be a positive integer")
	}

	app := fiber.New()
	// Log requests without visitor IP addresses so no personal data is written to disk.
	app.Use(logger.New(logger.Config{
		Format: "${time} | ${status} | ${latency} | ${method} | ${path}\n",
	}))
	port := cmp.Or(os.Getenv("APP_PORT"), ":"+cmp.Or(os.Getenv("PORT"), "3000"))
	hosted := os.Getenv("RENDER") == "true" || os.Getenv("FLY_APP_NAME") != ""
	databaseURL := os.Getenv("DATABASE_URL")
	if hosted || databaseURL != "" {
		if databaseURL == "" {
			return errors.New("DATABASE_URL is required in PostgreSQL mode")
		}
		if hosted && os.Getenv("DOMAIN") == "" {
			return errors.New("production deployment requires DOMAIN")
		}
		if hosted {
			dsn, err := url.Parse(databaseURL)
			if err != nil || (dsn.Scheme != "postgres" && dsn.Scheme != "postgresql") ||
				dsn.Query().Get("sslmode") != "verify-full" {
				return errors.New("production DATABASE_URL must use sslmode=verify-full")
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		store, err := database.OpenAccounts(ctx, databaseURL)
		cancel()
		if err != nil {
			return err
		}
		defer store.Close()
		origin := "https://" + domain
		if !hosted {
			origin = cmp.Or(strings.TrimSpace(os.Getenv("CURLY_ORIGIN")), defaultOrigin(domain))
		}
		adminPassword := os.Getenv("CURLY_ADMIN_PASSWORD")
		proxyHeader := os.Getenv("CURLY_PROXY_HEADER")
		setupAnonymousStore(
			app,
			store,
			routes.NewAccountHandler(store, domain, count, proxyHeader),
			loadSiteConfig(true, strings.TrimSpace(adminPassword) != ""),
			origin,
			adminPassword,
			proxyHeader,
			requireAdminSession(adminPassword, store.VerifyAdminSession),
		)
		return app.Listen(port)
	}

	user := os.Getenv("CURLZ_USERNAME")
	password := os.Getenv("CURLZ_PASSWORD")
	redisURL := os.Getenv("REDIS_URL")
	if (user == "") != (password == "") {
		return errors.New("CURLZ_USERNAME and CURLZ_PASSWORD must both be set when authentication is enabled")
	}

	store, err := database.Open(redisURL)
	if err != nil {
		return err
	}
	defer store.Close()

	setupRoutes(app, routes.New(store, domain, quota, user), domain, user, password, false)
	return app.Listen(port)
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
