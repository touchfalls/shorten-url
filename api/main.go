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

func home(c fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.SendFile("web/dist/index.html")
}

func setupShell(app *fiber.App, key string) {
	app.Get("/_curlz/config", func(c fiber.Ctx) error {
		c.Set(fiber.HeaderCacheControl, "no-store")
		return c.JSON(fiber.Map{"publishable_key": key})
	})
	app.Get("/_curlz/health", func(c fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) })
	app.Get("/_curlz/assets/*", static.New("web/dist/assets"))
}

func setupRoutes(app *fiber.App, handler routes.Handler, domain, user, password string, hosted bool) {
	setupShell(app, "")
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

func setupAccounts(app *fiber.App, handler routes.AccountHandler, key, adminID string, auth fiber.Handler) {
	setupShell(app, key)
	app.Get("/", home)
	app.Get("/_curlz/links", home)
	app.Get("/_curlz/admin", home)
	app.Post("/api/v1", auth, handler.ShortenURL)
	app.Get("/api/v1/links", auth, handler.Dashboard)
	admin := routes.RequireAdmin(adminID)
	app.Get("/api/v1/admin/access", auth, admin, func(c fiber.Ctx) error { return c.SendStatus(fiber.StatusNoContent) })
	app.Get("/api/v1/admin/links", auth, admin, handler.ModerationLinks)
	app.Post("/api/v1/admin/links/:id/:action", auth, admin, handler.ModerateLink)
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
	app.Use(logger.New())
	port := cmp.Or(os.Getenv("APP_PORT"), ":"+cmp.Or(os.Getenv("PORT"), "3000"))
	hosted := os.Getenv("RENDER") == "true" || os.Getenv("FLY_APP_NAME") != ""
	publishableKey := os.Getenv("CLERK_PUBLISHABLE_KEY")
	databaseURL := os.Getenv("DATABASE_URL")
	if hosted || publishableKey != "" || databaseURL != "" {
		if publishableKey == "" || databaseURL == "" {
			return errors.New("accounts require CLERK_PUBLISHABLE_KEY and DATABASE_URL")
		}
		if hosted && (os.Getenv("DOMAIN") == "" || !strings.HasPrefix(publishableKey, "pk_live_")) {
			return errors.New("production accounts require DOMAIN and a live Clerk publishable key")
		}
		if hosted {
			dsn, err := url.Parse(databaseURL)
			if err != nil || (dsn.Scheme != "postgres" && dsn.Scheme != "postgresql") ||
				dsn.Query().Get("sslmode") != "verify-full" {
				return errors.New("production DATABASE_URL must use sslmode=verify-full")
			}
		}
		issuer, err := clerkIssuer(publishableKey)
		if err != nil {
			return err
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
			origin = cmp.Or(os.Getenv("CLERK_ORIGIN"), "http://"+domain)
		}
		setupAccounts(app, routes.NewAccountHandler(store, domain, count), publishableKey, os.Getenv("CURLY_ADMIN_USER_ID"), clerkAuth(issuer, origin))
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
