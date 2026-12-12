package routes

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"mime"
	"strconv"
	"strings"
	"sync"
	"time"
	"uuid"

	"shorten-url/api/database"

	"github.com/gofiber/fiber/v3"
)

// QuotaLimiter tracks anonymous link creation quotas in RAM using an ephemeral salted hash
// of the client address, so no visitor IP addresses are ever written to PostgreSQL or logs.
// shortcut: in-memory quota resets on server restart and is per-instance; move to Redis if horizontally scaled
type QuotaLimiter struct {
	mu      sync.Mutex
	salt    [16]byte
	window  time.Duration
	quota   int
	entries map[string]*quotaBucket
}

type quotaBucket struct {
	created  []time.Time
	refunded []time.Time
}

func NewQuotaLimiter(quota int, window time.Duration) *QuotaLimiter {
	var salt [16]byte
	_, _ = rand.Read(salt[:])
	return &QuotaLimiter{
		salt:    salt,
		window:  window,
		quota:   quota,
		entries: make(map[string]*quotaBucket),
	}
}

func (q *QuotaLimiter) key(raw string) string {
	h := sha256.New()
	_, _ = h.Write(q.salt[:])
	_, _ = h.Write([]byte(raw))
	return hex.EncodeToString(h.Sum(nil))
}

func pruneTimes(times []time.Time, cutoff time.Time) []time.Time {
	keep := times[:0]
	for _, ts := range times {
		if ts.After(cutoff) {
			keep = append(keep, ts)
		}
	}
	return keep
}

func (q *QuotaLimiter) bucketLocked(k string, now time.Time) *quotaBucket {
	cutoff := now.Add(-q.window)
	if len(q.entries) > 2048 {
		for ek, eb := range q.entries {
			eb.created = pruneTimes(eb.created, cutoff)
			eb.refunded = pruneTimes(eb.refunded, cutoff)
			if len(eb.created) == 0 && len(eb.refunded) == 0 {
				delete(q.entries, ek)
			}
		}
	}
	b := q.entries[k]
	if b == nil {
		b = &quotaBucket{}
		q.entries[k] = b
		return b
	}
	b.created = pruneTimes(b.created, cutoff)
	b.refunded = pruneTimes(b.refunded, cutoff)
	return b
}

func (q *QuotaLimiter) stateLocked(b *quotaBucket, now time.Time) (int, time.Duration) {
	used := len(b.created) - len(b.refunded)
	remaining := max(0, q.quota-used)
	reset := q.window
	if len(b.created) > 0 {
		reset = max(0, b.created[0].Add(q.window).Sub(now))
	}
	return remaining, reset
}

func (q *QuotaLimiter) Reserve(client string) (remaining int, reset time.Duration, ok bool) {
	now := time.Now()
	k := q.key(client)
	q.mu.Lock()
	defer q.mu.Unlock()
	b := q.bucketLocked(k, now)
	remaining, reset = q.stateLocked(b, now)
	if remaining == 0 {
		return 0, reset, false
	}
	b.created = append(b.created, now)
	remaining, reset = q.stateLocked(b, now)
	return remaining, reset, true
}

func (q *QuotaLimiter) Cancel(client string) {
	now := time.Now()
	k := q.key(client)
	q.mu.Lock()
	defer q.mu.Unlock()
	b := q.bucketLocked(k, now)
	if len(b.created) > 0 {
		b.created = b.created[:len(b.created)-1]
	}
}

func (q *QuotaLimiter) Refund(client string) (int, time.Duration) {
	now := time.Now()
	k := q.key(client)
	q.mu.Lock()
	defer q.mu.Unlock()
	b := q.bucketLocked(k, now)
	b.refunded = append(b.refunded, now)
	return q.stateLocked(b, now)
}

func ClientKey(c fiber.Ctx, proxyHeader string) string {
	if proxyHeader != "" {
		if value := strings.TrimSpace(c.Get(proxyHeader)); value != "" {
			if first, _, ok := strings.Cut(value, ","); ok {
				value = strings.TrimSpace(first)
			}
			if value != "" {
				return value
			}
		}
	}
	return c.IP()
}

type AccountHandler struct {
	store       *database.Accounts
	domain      string
	limiter     *QuotaLimiter
	proxyHeader string
}

type anonymousResponse struct {
	ID              int64         `json:"id"`
	URL             string        `json:"url"`
	CustomShort     string        `json:"short"`
	Expiry          time.Duration `json:"expiry"`
	XRateRemaining  int           `json:"rate_limit"`
	XRateLimitReset time.Duration `json:"rate_limit_reset"`
	ManageToken     string        `json:"manage_token"`
}

func NewAccountHandler(store *database.Accounts, domain string, quota int, proxyHeader string) AccountHandler {
	return AccountHandler{
		store:       store,
		domain:      domain,
		limiter:     NewQuotaLimiter(quota, quotaWindow),
		proxyHeader: strings.TrimSpace(proxyHeader),
	}
}

func (h AccountHandler) ShortenURL(c fiber.Ctx) error {
	contentType, _, err := mime.ParseMediaType(c.Get(fiber.HeaderContentType))
	if err != nil || contentType != fiber.MIMEApplicationJSON {
		return c.Status(fiber.StatusUnsupportedMediaType).JSON(fiber.Map{"error": "expected application/json"})
	}
	body, validation := readShortenRequest(c, h.domain)
	if validation != nil {
		return c.Status(validation.Code).JSON(fiber.Map{"error": validation.Message})
	}

	client := ClientKey(c, h.proxyHeader)
	remaining, reset, allowed := h.limiter.Reserve(client)
	if !allowed {
		return c.Status(fiber.StatusTooManyRequests).JSON(fiber.Map{
			"error":            "Rate limit exceeded",
			"rate_limit_reset": max(1, (reset+time.Minute-1)/time.Minute),
		})
	}

	ctx, cancel := context.WithTimeout(c.Context(), 8*time.Second)
	defer cancel()
	id := body.CustomShort
	var created database.CreatedLink
	for range 3 {
		id = body.CustomShort
		if id == "" {
			id = uuid.New().String()[:8]
		}
		created, err = h.store.Create(ctx, id, body.URL, body.Expiry*time.Hour)
		if !errors.Is(err, database.ErrAliasTaken) || body.CustomShort != "" {
			break
		}
	}

	if err != nil {
		h.limiter.Cancel(client)
	}
	switch {
	case errors.Is(err, database.ErrAliasTaken) && body.CustomShort != "":
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "URL custom short is already in use"})
	case err != nil:
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Unable to connect to server"})
	default:
		return c.JSON(anonymousResponse{
			ID:              created.ID,
			URL:             body.URL,
			CustomShort:     h.domain + "/" + id,
			Expiry:          body.Expiry,
			XRateRemaining:  remaining,
			XRateLimitReset: max(0, reset/time.Minute),
			ManageToken:     created.ManageToken,
		})
	}
}

func (h AccountHandler) DisableLink(c fiber.Ctx) error {
	contentType, _, err := mime.ParseMediaType(c.Get(fiber.HeaderContentType))
	if err != nil || contentType != fiber.MIMEApplicationJSON {
		return c.Status(fiber.StatusUnsupportedMediaType).JSON(fiber.Map{"error": "expected application/json"})
	}
	id, err := strconv.ParseInt(c.Params("id"), 10, 64)
	if err != nil || id <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid link id"})
	}
	var body struct {
		Token string `json:"token"`
	}
	if err := c.Bind().Body(&body); err != nil || strings.TrimSpace(body.Token) == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid manage token"})
	}

	ctx, cancel := context.WithTimeout(c.Context(), 8*time.Second)
	defer cancel()
	err = h.store.DisableByToken(ctx, id, strings.TrimSpace(body.Token))
	if errors.Is(err, database.ErrLinkMissing) {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "link not found or already inactive"})
	}
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Unable to connect to server"})
	}
	remaining, reset := h.limiter.Refund(ClientKey(c, h.proxyHeader))
	return c.JSON(fiber.Map{
		"rate_limit":       remaining,
		"rate_limit_reset": max(0, reset/time.Minute),
	})
}

func (h AccountHandler) ResolveURL(c fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	ctx, cancel := context.WithTimeout(c.Context(), 8*time.Second)
	defer cancel()
	target, err := h.store.Resolve(ctx, c.Params("url"), c.Method() == fiber.MethodGet)
	if errors.Is(err, database.ErrLinkMissing) {
		return sendMissingLink(c)
	}
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "cannot connect to database"})
	}
	return c.Redirect().Status(fiber.StatusMovedPermanently).To(target)
}

func (h AccountHandler) ModerationLinks(c fiber.Ctx) error {
	var cursor int64
	if value := c.Query("before"); value != "" {
		var err error
		cursor, err = strconv.ParseInt(value, 10, 64)
		if err != nil || cursor <= 0 {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid cursor"})
		}
	}
	status := c.Query("status")
	if status != "" && status != "active" && status != "blocked" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid status"})
	}
	query := strings.TrimSpace(c.Query("q"))
	if len(query) > 256 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid query"})
	}
	ctx, cancel := context.WithTimeout(c.Context(), 8*time.Second)
	defer cancel()
	result, err := h.store.ModerationLinks(ctx, cursor, status, query)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Unable to connect to server"})
	}
	return c.JSON(result)
}

func (h AccountHandler) ModerateLink(c fiber.Ctx) error {
	id, err := strconv.ParseInt(c.Params("id"), 10, 64)
	if err != nil || id <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid link id"})
	}
	var blocked bool
	switch c.Params("action") {
	case "block":
		blocked = true
	case "restore":
		blocked = false
	default:
		return c.SendStatus(fiber.StatusNotFound)
	}
	ctx, cancel := context.WithTimeout(c.Context(), 8*time.Second)
	defer cancel()
	err = h.store.SetBlocked(ctx, id, blocked)
	if errors.Is(err, database.ErrLinkMissing) {
		return c.SendStatus(fiber.StatusNotFound)
	}
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Unable to connect to server"})
	}
	return c.SendStatus(fiber.StatusNoContent)
}
