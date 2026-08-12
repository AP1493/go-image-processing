package controller

import (
	"errors"
	"fmt"
	"log"
	"net/mail"
	"strconv"
	"strings"

	"github.com/AP1493/go-image-processing/internal/handler"
	"github.com/AP1493/go-image-processing/internal/models"
	"github.com/AP1493/go-image-processing/pkg/bcrypt"
	"github.com/AP1493/go-image-processing/pkg/jwt"
	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

const MinPasswordLength = 8

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type registerRequest struct {
	Name     string `json:"name"`
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (r registerRequest) validate() error {
	if strings.TrimSpace(r.Name) == "" {
		return errors.New("name is required")
	}
	if _, err := mail.ParseAddress(r.Email); err != nil {
		return errors.New("a valid email is required")
	}
	if len(r.Password) < MinPasswordLength {
		return fmt.Errorf("password must be at least %d characters", MinPasswordLength)
	}
	return nil
}

func RegisterUser(c *fiber.Ctx, handlerService *handler.HandlerService) error {
	var req registerRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid request body",
			"err":     err.Error(),
		})
	}
	if err := req.validate(); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": err.Error(),
		})
	}

	hash, err := bcrypt.HashPassword(req.Password)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to hash password",
		})
	}

	user := models.User{
		Name:         strings.TrimSpace(req.Name),
		Email:        strings.ToLower(strings.TrimSpace(req.Email)),
		HashPassword: hash,
	}
	if err := handlerService.CreateUser(&user); err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			return c.Status(fiber.StatusConflict).JSON(fiber.Map{
				"message": "An account with that email already exists",
			})
		}
		log.Printf("register user %s: %v", user.Email, err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to create user",
		})
	}

	token, err := jwt.GenerateToken(user.Name, user.Email)
	if err != nil {
		log.Printf("register user %s: generate token: %v", user.Email, err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to generate token",
		})
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"message": "User created successfully",
		"user":    user,
		"token":   token,
	})
}

func GetUsers(c *fiber.Ctx, handlerService *handler.HandlerService) error {
	users, err := handlerService.GetAllUser()
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Failed to get users",
			"err":     err.Error(),
		})
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"data": users,
	})
}

func GetUserById(c *fiber.Ctx, handlerService *handler.HandlerService) error {
	id := c.Params("id")
	intId, err := strconv.Atoi(id)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": fmt.Sprintf("invalid id %s", id),
			"err":     err.Error(),
		})
	}
	user, err := handlerService.GetUserById(uint(intId))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": fmt.Sprintf("Failed to get user with id %s", id),
			"err":     err.Error(),
		})
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"data": user,
	})
}

func UpdateUser(c *fiber.Ctx, handlerService *handler.HandlerService) error {
	email := c.Params("email")
	var user models.User
	if err := c.BodyParser(&user); err != nil {
		return err
	}
	if err := handlerService.UpdateUser(email, user); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": fmt.Sprintf("Failed to update user with email %s", email),
			"err":     err.Error(),
		})
	}
	return c.Status(fiber.StatusAccepted).JSON(fiber.Map{
		"message": "User updated successfully",
	})
}

func DeleteUser(c *fiber.Ctx, handlerService *handler.HandlerService) error {
	email := c.Params("email")
	if err := handlerService.DeleteUserByEmail(email); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": fmt.Sprintf("Failed to delete user with email %s", email),
			"err":     err.Error(),
		})
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "User deleted successfully",
	})
}

func GetUserByEmail(c *fiber.Ctx, handlerService *handler.HandlerService) error {
	email := c.Params("email")
	user, err := handlerService.GetUserByEmail(email)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": fmt.Sprintf("Failed to get user with email %s", email),
			"err":     err.Error(),
		})
	}
	return c.Status(fiber.StatusFound).JSON(fiber.Map{
		"data": user,
	})
}

func LoginUser(c *fiber.Ctx, handlerService *handler.HandlerService) error {
	var req loginRequest
	if err := c.BodyParser(&req); err != nil {
		return err
	}
	dbUser, err := handlerService.GetUserByEmail(strings.ToLower(strings.TrimSpace(req.Email)))
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			log.Printf("login %s: %v", req.Email, err)
		}
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Invalid email or password",
		})
	}
	if !bcrypt.CheckPasswordHash(req.Password, dbUser.HashPassword) {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Invalid email or password",
		})
	}
	token, err := jwt.GenerateToken(dbUser.Name, dbUser.Email)
	if err != nil {
		log.Printf("login %s: generate token: %v", dbUser.Email, err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to generate token",
		})
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Login successful",
		"user":    dbUser,
		"token":   token,
	})
}
