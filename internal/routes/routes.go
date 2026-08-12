package routes

import (
	"time"

	"github.com/AP1493/go-image-processing/internal/controller"
	"github.com/AP1493/go-image-processing/internal/handler"
	"github.com/AP1493/go-image-processing/internal/middleware"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/limiter"
)

func NewRouteSetup(app *fiber.App, handlerService *handler.HandlerService) {
	register := func(c *fiber.Ctx) error {
		return controller.RegisterUser(c, handlerService)
	}
	login := func(c *fiber.Ctx) error {
		return controller.LoginUser(c, handlerService)
	}

	app.Post("/users", register)
	app.Post("/users/login", login)
	// Aliases matching the project specification.
	app.Post("/register", register)
	app.Post("/login", login)

	auth := app.Group("/users", middleware.AuthMiddleware())
	auth.Get("", func(c *fiber.Ctx) error {
		return controller.GetUsers(c, handlerService)
	})
	auth.Get("/:id", func(c *fiber.Ctx) error {
		return controller.GetUserById(c, handlerService)
	})
	auth.Get("/email/:email", func(c *fiber.Ctx) error {
		return controller.GetUserByEmail(c, handlerService)
	})
	auth.Put("/:email", func(c *fiber.Ctx) error {
		return controller.UpdateUser(c, handlerService)
	})
	auth.Delete("/:email", func(c *fiber.Ctx) error {
		return controller.DeleteUser(c, handlerService)
	})

	images := app.Group("/images", middleware.AuthMiddleware())
	images.Post("", func(c *fiber.Ctx) error {
		return controller.UploadImage(c, handlerService)
	})
	images.Get("", func(c *fiber.Ctx) error {
		return controller.GetAllImages(c, handlerService)
	})
	images.Get("/:id", func(c *fiber.Ctx) error {
		return controller.GetImageById(c, handlerService)
	})
	images.Delete("/:id", func(c *fiber.Ctx) error {
		return controller.DeleteImage(c, handlerService)
	})

	// Transformation decodes the whole image into memory, so it is rate limited
	// per authenticated user rather than per IP.
	images.Post("/:id/transform", limiter.New(limiter.Config{
		Max:        10,
		Expiration: time.Minute,
		KeyGenerator: func(c *fiber.Ctx) string {
			email, _ := c.Locals("email").(string)
			return email
		},
		LimitReached: func(c *fiber.Ctx) error {
			return c.Status(fiber.StatusTooManyRequests).JSON(fiber.Map{
				"message": "Too many transformation requests. Please try again shortly.",
			})
		},
	}), func(c *fiber.Ctx) error {
		return controller.TransformImage(c, handlerService)
	})
}
