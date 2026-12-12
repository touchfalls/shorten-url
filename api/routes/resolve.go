package routes

import (
	"shorten-url/api/database"

	"github.com/go-redis/redis/v8"
	"github.com/gofiber/fiber/v3"
)

func ResolveURL(c fiber.Ctx) error {
	url := c.Params("url")

	r := database.CreateClient(0)
	defer r.Close()

	value, err := r.Get(database.Ctx, url).Result()
	if err == redis.Nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"error": "short not found in the database",
		})
	} else if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "cannot connect to database",
		})
	}

	rInr := database.CreateClient(1)
	defer rInr.Close()

	_ = rInr.Incr(database.Ctx, "counter")

	// return c.Redirect().Status(fiber.StatusMovedPermanently).To(value) // StatusMovedPermanently - 301
	return c.Redirect().Status(301).To(value)

}
