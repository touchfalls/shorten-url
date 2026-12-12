package main

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"mime"
	"os"
	"shorten-url/api/database"
	"shorten-url/api/routes"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/basicauth"
	"github.com/gofiber/fiber/v3/middleware/logger"
	"github.com/gofiber/fiber/v3/middleware/static"
	"github.com/joho/godotenv"
)

func setupRoutes(app *fiber.App, handler routes.Handler, domain, user, password string, hosted bool) {
	home := func(c fiber.Ctx) error {
		c.Set(fiber.HeaderCacheControl, "no-store")
		return c.SendFile("web/dist/index.html")
	}

	if user == "" {
		app.Get("/", home)
		app.Post("/api/v1", handler.ShortenURL)
	} else {
		digest := sha256.Sum256([]byte(password))
		auth := basicauth.New(basicauth.Config{
			Realm: "Curlz",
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

	app.Get("/_curlz/health", func(c fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) })
	app.Get("/_curlz/assets/*", static.New("web/dist/assets"))
	app.Get("/:url", handler.ResolveURL)
}

func run() error {
	_ = godotenv.Load()
	domain := cmp.Or(os.Getenv("DOMAIN"), "localhost:3000")
	quota := cmp.Or(os.Getenv("API_QUOTA"), "10")
	if count, err := strconv.Atoi(quota); err != nil || count <= 0 {
		return errors.New("API_QUOTA must be a positive integer")
	}

	user := os.Getenv("CURLZ_USERNAME")
	password := os.Getenv("CURLZ_PASSWORD")
	hosted := os.Getenv("RENDER") == "true"
	redisURL := os.Getenv("REDIS_URL")
	if (user == "") != (password == "") || (hosted && user == "") {
		return errors.New("CURLZ_USERNAME and CURLZ_PASSWORD must both be set when authentication is enabled")
	}
	if hosted && (os.Getenv("DOMAIN") == "" || !strings.HasPrefix(redisURL, "rediss://")) {
		return errors.New("Render requires DOMAIN and a TLS REDIS_URL")
	}

	store, err := database.Open(redisURL)
	if err != nil {
		return err
	}
	defer store.Close()

	app := fiber.New()
	app.Use(logger.New())
	setupRoutes(app, routes.New(store, domain, quota, user), domain, user, password, hosted)
	port := cmp.Or(os.Getenv("APP_PORT"), ":"+cmp.Or(os.Getenv("PORT"), "3000"))
	return app.Listen(port)
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
