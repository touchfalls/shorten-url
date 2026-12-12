package routes

import (
	"errors"
	"strings"

	"github.com/go-redis/redis/v8"
	"github.com/gofiber/fiber/v3"
)

const missingLinkHTML = `<!doctype html>
<html lang="ru">
<head>
  <meta charset="UTF-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <title>Ссылка недоступна — curly</title>
  <style>
    body { margin: 0; font-family: system-ui, -apple-system, sans-serif; background: #f5f6f2; color: #202b25; display: grid; place-items: center; min-height: 100svh; padding: 1.5rem; }
    main { max-width: 28rem; background: #fff; border: 1px solid #cbd4cc; border-radius: .875rem; padding: 1.5rem 1.75rem; }
    h1 { margin: 0 0 .5rem; font-size: 1.375rem; }
    p { margin: 0 0 1.125rem; color: #536157; line-height: 1.55; }
    a { color: #274c3c; font-weight: 600; }
  </style>
</head>
<body>
  <main>
    <h1>Ссылка недоступна</h1>
    <p>Короткая ссылка не найдена, срок её действия истёк либо она была отключена владельцем или модератором за нарушение правил сервиса.</p>
    <a href="/">Перейти на главную curly</a>
  </main>
</body>
</html>`

func sendMissingLink(c fiber.Ctx) error {
	if strings.Contains(c.Get(fiber.HeaderAccept), fiber.MIMETextHTML) {
		c.Set(fiber.HeaderContentType, fiber.MIMETextHTMLCharsetUTF8)
		return c.Status(fiber.StatusNotFound).SendString(missingLinkHTML)
	}
	return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
		"error": "short not found in the database",
	})
}

func (h Handler) ResolveURL(c fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	ctx := c.Context()
	value, err := h.store.Links.Get(ctx, h.store.LinkKey(c.Params("url"))).Result()
	if errors.Is(err, redis.Nil) {
		return sendMissingLink(c)
	} else if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "cannot connect to database",
		})
	}

	_ = h.store.Stats.Incr(ctx, h.store.CounterKey()).Err()
	return c.Redirect().Status(fiber.StatusMovedPermanently).To(value)
}
