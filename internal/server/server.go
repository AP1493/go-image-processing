package server

import (
	"errors"
	"time"

	"github.com/gofiber/fiber/v2"
)

func NewFiberApp() *fiber.App {
	app := fiber.New(fiber.Config{
		AppName:      "Image Processing API",
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  10 * time.Second,
		BodyLimit:    10 * 1024 * 1024,
		ErrorHandler: jsonErrorHandler,
	})
	return app
}

// jsonErrorHandler renders any error returned by a handler as JSON, so errors
// built with fiber.NewError match the shape of every other response.
func jsonErrorHandler(c *fiber.Ctx, err error) error {
	code := fiber.StatusInternalServerError
	message := "Internal server error"

	var fiberErr *fiber.Error
	if errors.As(err, &fiberErr) {
		code = fiberErr.Code
		message = fiberErr.Message
	}

	return c.Status(code).JSON(fiber.Map{"message": message})
}
