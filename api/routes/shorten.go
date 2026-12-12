package routes

import (
	"cmp"
	"errors"
	"math"
	"net"
	"net/url"
	"regexp"
	"shorten-url/api/database"
	"shorten-url/api/helpers"
	"strings"
	"time"
	"uuid"

	"github.com/go-redis/redis/v8"
	"github.com/gofiber/fiber/v3"
)

const quotaWindow = 30 * time.Minute

var shortName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

type Handler struct {
	store  *database.Store
	domain string
	quota  string
	owner  string
}

func New(store *database.Store, domain, quota, owner string) Handler {
	return Handler{store: store, domain: domain, quota: quota, owner: owner}
}

type request struct {
	URL         string        `json:"url"`
	CustomShort string        `json:"short"`
	Expiry      time.Duration `json:"expiry"`
}

type response struct {
	URL             string        `json:"url"`
	CustomShort     string        `json:"short"`
	Expiry          time.Duration `json:"expiry"`
	XRateRemaining  int           `json:"rate_limit"`
	XRateLimitReset time.Duration `json:"rate_limit_reset"`
}

func hasRestrictedHostSuffix(host string) bool {
	for _, suffix := range []string{".onion", ".i2p", ".local", ".localhost", ".internal", ".arpa"} {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

func readShortenRequest(c fiber.Ctx, domain string) (request, *fiber.Error) {
	var body request
	if err := c.Bind().Body(&body); err != nil {
		return body, fiber.NewError(fiber.StatusBadRequest, "cannot parse json")
	}

	body.URL = strings.TrimSpace(body.URL)
	if body.URL != "" {
		body.URL = helpers.EnforceHTTP(body.URL)
	}

	u, err := url.Parse(body.URL)
	host := ""
	if err == nil {
		host = strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	}
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || !strings.Contains(host, ".") {
		return body, fiber.NewError(fiber.StatusBadRequest, "invalid url")
	}
	if net.ParseIP(host) != nil || hasRestrictedHostSuffix(host) {
		return body, fiber.NewError(fiber.StatusBadRequest, "restricted url host")
	}

	if !helpers.RemoveDomainError(body.URL, domain) {
		return body, fiber.NewError(fiber.StatusServiceUnavailable, "you can't hack system")
	}

	if body.CustomShort != "" && !shortName.MatchString(body.CustomShort) {
		return body, fiber.NewError(fiber.StatusBadRequest, "invalid short")
	}
	if body.Expiry <= 0 {
		body.Expiry = 24
	}
	if body.Expiry > math.MaxInt64/time.Hour {
		return body, fiber.NewError(fiber.StatusBadRequest, "invalid expiry")
	}
	return body, nil
}

func (h Handler) ShortenURL(c fiber.Ctx) error {
	body, validation := readShortenRequest(c, h.domain)
	if validation != nil {
		return c.Status(validation.Code).JSON(fiber.Map{"error": validation.Message})
	}
	id := body.CustomShort
	ctx := c.Context()
	quotaKey := h.store.QuotaKey(cmp.Or(h.owner, c.IP()))
	stats := h.store.Stats
	available, err := stats.Get(ctx, quotaKey).Int()
	if errors.Is(err, redis.Nil) {
		_, err = stats.SetNX(ctx, quotaKey, h.quota, quotaWindow).Result()
		if err == nil {
			available, err = stats.Get(ctx, quotaKey).Int()
		}
	}
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "cannot connect to database"})
	}
	if available <= 0 {
		ttl, _ := stats.TTL(ctx, quotaKey).Result()
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"error":            "Rate limit exceeded",
			"rate_limit_reset": max(0, ttl/time.Minute),
		})
	}

	if id == "" {
		id = uuid.New().String()[:6]
	}
	saved, err := h.store.Links.SetNX(ctx, h.store.LinkKey(id), body.URL, body.Expiry*time.Hour).Result()
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Unable to connect to server"})
	}
	if !saved {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "URL custom short is already in use"})
	}

	remaining, err := stats.Decr(ctx, quotaKey).Result()
	if err != nil {
		remaining = int64(available - 1)
	}
	ttl, _ := stats.TTL(ctx, quotaKey).Result()
	return c.JSON(response{
		URL:             body.URL,
		CustomShort:     h.domain + "/" + id,
		Expiry:          body.Expiry,
		XRateRemaining:  int(max(0, remaining)),
		XRateLimitReset: max(0, ttl/time.Minute),
	})
}
