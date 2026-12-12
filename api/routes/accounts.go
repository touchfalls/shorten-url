package routes

import (
	"context"
	"errors"
	"mime"
	"strconv"
	"time"
	"uuid"

	"shorten-url/api/database"

	"github.com/gofiber/fiber/v3"
)

type accountSubjectKey struct{}

func SetAccountSubject(c fiber.Ctx, subject string) {
	c.Locals(accountSubjectKey{}, subject)
}

type AccountHandler struct {
	store  *database.Accounts
	domain string
	quota  int
}

func NewAccountHandler(store *database.Accounts, domain string, quota int) AccountHandler {
	return AccountHandler{store: store, domain: domain, quota: quota}
}

func (h AccountHandler) ShortenURL(c fiber.Ctx) error {
	subject, _ := c.Locals(accountSubjectKey{}).(string)
	if subject == "" {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "sign in required"})
	}
	contentType, _, err := mime.ParseMediaType(c.Get(fiber.HeaderContentType))
	if err != nil || contentType != fiber.MIMEApplicationJSON {
		return c.Status(fiber.StatusUnsupportedMediaType).JSON(fiber.Map{"error": "expected application/json"})
	}
	body, validation := readShortenRequest(c, h.domain)
	if validation != nil {
		return c.Status(validation.Code).JSON(fiber.Map{"error": validation.Message})
	}

	ctx, cancel := context.WithTimeout(c.Context(), 8*time.Second)
	defer cancel()
	id := body.CustomShort
	var allowance database.Allowance
	for range 3 {
		id = body.CustomShort
		if id == "" {
			id = uuid.New().String()[:8]
		}
		allowance, err = h.store.Create(ctx, subject, id, body.URL, body.Expiry*time.Hour, h.quota)
		if !errors.Is(err, database.ErrAliasTaken) || body.CustomShort != "" {
			break
		}
	}

	switch {
	case errors.Is(err, database.ErrQuotaExceeded):
		return c.Status(fiber.StatusTooManyRequests).JSON(fiber.Map{
			"error": "Rate limit exceeded", "rate_limit_reset": max(1, (allowance.Reset+time.Minute-1)/time.Minute),
		})
	case errors.Is(err, database.ErrAliasTaken) && body.CustomShort != "":
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "URL custom short is already in use"})
	case err != nil:
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Unable to connect to server"})
	default:
		return c.JSON(response{
			URL: body.URL, CustomShort: h.domain + "/" + id, Expiry: body.Expiry,
			XRateRemaining: allowance.Remaining, XRateLimitReset: max(0, allowance.Reset/time.Minute),
		})
	}
}

func (h AccountHandler) Dashboard(c fiber.Ctx) error {
	subject, _ := c.Locals(accountSubjectKey{}).(string)
	if subject == "" {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "sign in required"})
	}
	var cursor int64
	if value := c.Query("before"); value != "" {
		var err error
		cursor, err = strconv.ParseInt(value, 10, 64)
		if err != nil || cursor <= 0 {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid cursor"})
		}
	}
	ctx, cancel := context.WithTimeout(c.Context(), 8*time.Second)
	defer cancel()
	result, err := h.store.Dashboard(ctx, subject, cursor)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Unable to connect to server"})
	}
	return c.JSON(result)
}

func (h AccountHandler) ResolveURL(c fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	ctx, cancel := context.WithTimeout(c.Context(), 8*time.Second)
	defer cancel()
	target, err := h.store.Resolve(ctx, c.Params("url"), c.Method() == fiber.MethodGet)
	if errors.Is(err, database.ErrLinkMissing) {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "short not found in the database"})
	}
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "cannot connect to database"})
	}
	return c.Redirect().Status(fiber.StatusMovedPermanently).To(target)
}
