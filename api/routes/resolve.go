package routes

import (
	"errors"

	"github.com/go-redis/redis/v8"
	"github.com/gofiber/fiber/v3"
)

func (h Handler) ResolveURL(c fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	ctx := c.Context()
	value, err := h.store.Links.Get(ctx, h.store.LinkKey(c.Params("url"))).Result()
	if errors.Is(err, redis.Nil) {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"error": "short not found in the database",
		})
	} else if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "cannot connect to database",
		})
	}

	_ = h.store.Stats.Incr(ctx, h.store.CounterKey()).Err()
	return c.Redirect().Status(fiber.StatusMovedPermanently).To(value)
}
