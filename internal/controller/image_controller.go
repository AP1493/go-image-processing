package controller

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/AP1493/go-image-processing/internal/handler"
	"github.com/AP1493/go-image-processing/internal/models"
	"github.com/AP1493/go-image-processing/pkg/imageproc"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type ImageResponse struct {
	models.Image
	Url string `json:"url"`
}

// MaxUploadSize must stay in sync with BodyLimit in internal/server.
const MaxUploadSize = 10 * 1024 * 1024

// Pagination defaults for the image list endpoint.
const (
	DefaultPage  = 1
	DefaultLimit = 10
	MaxLimit     = 100
)

var AllowedTypes = map[string]string{
	"image/jpeg": ".jpg",
	"image/png":  ".png",
	"image/webp": ".webp",
}

func getEmailFromContext(c *fiber.Ctx) (string, error) {
	email, ok := c.Locals("email").(string)
	if !ok || email == "" {
		return "", fmt.Errorf("unauthorized")
	}
	return email, nil
}

func loadImageFromId(c *fiber.Ctx, handlerService *handler.HandlerService) (*models.Image, error) {
	email, err := getEmailFromContext(c)
	if err != nil {
		return nil, fiber.NewError(fiber.StatusUnauthorized, "Unauthorized")
	}

	imageId, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return nil, fiber.NewError(fiber.StatusBadRequest, "Invalid image ID")
	}

	image, err := handlerService.GetImageFromId(imageId, email)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fiber.NewError(fiber.StatusNotFound, "Image not found")
		}

		log.Printf("get image %d: %v", imageId, err)
		return nil, fiber.NewError(fiber.StatusInternalServerError, "Failed to retrieve image")
	}
	return image, nil
}

func UploadImage(c *fiber.Ctx, handlerService *handler.HandlerService) error {
	email, err := getEmailFromContext(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": err.Error(),
		})
	}

	fileHeader, err := c.FormFile("image")
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Failed to get image from request",
			"err":     err.Error(),
		})
	}

	if fileHeader.Size > MaxUploadSize {
		return c.Status(fiber.StatusRequestEntityTooLarge).JSON(fiber.Map{
			"message": fmt.Sprintf("Image is too large. Maximum size is %d MB", MaxUploadSize/(1024*1024)),
		})
	}

	file, err := fileHeader.Open()
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Failed to open image file",
			"err":     err.Error(),
		})
	}
	defer file.Close()

	// fileHeader.Header.Get("Content-Type") is client-supplied and trivially forged,
	// so sniff the real type from the first bytes instead.
	buf := make([]byte, 512)
	n, err := file.Read(buf)
	if err != nil && err != io.EOF {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Failed to read image file",
			"err":     err.Error(),
		})
	}
	contentType := http.DetectContentType(buf[:n])

	// Strip any parameters (e.g. "image/jpeg; charset=utf-8" -> "image/jpeg")
	// before comparing, so a parameterised type is not rejected by mistake.
	if parsed, _, err := mime.ParseMediaType(contentType); err == nil {
		contentType = parsed
	}

	// AllowedTypes is the single whitelist: a miss is an unsupported format.
	ext, ok := AllowedTypes[contentType]
	if !ok {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid image format. Only JPEG, PNG and WebP are allowed",
		})
	}

	// Sniffing consumed the first bytes, rewind before uploading.
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to reset file pointer",
			"err":     err.Error(),
		})
	}

	key := fmt.Sprintf("users/%s/%s%s", email, uuid.NewString(), ext)

	if err := handlerService.Upload(c.UserContext(), key, contentType, file); err != nil {
		log.Printf("upload image: put object %s: %v", key, err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to upload image",
		})
	}

	image := models.Image{
		UserEmail:    email,
		Key:          key,
		OriginalName: fileHeader.Filename,
		ContentType:  contentType,
		Size:         fileHeader.Size,
	}

	if err := handlerService.CreateImageRecord(&image); err != nil {
		log.Printf("upload image: create record %s: %v", key, err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to create image record",
		})
	}

	url, err := handlerService.PresignGetURL(c.UserContext(), key)
	if err != nil {
		log.Printf("upload image: presign %s: %v", key, err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to generate image URL",
		})
	}

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"message": "Image uploaded successfully",
		"data":    ImageResponse{Image: image, Url: url},
	})
}

func GetImageById(c *fiber.Ctx, handlerService *handler.HandlerService) error {
	image, err := loadImageFromId(c, handlerService)
	if err != nil {
		return err
	}

	url, err := handlerService.PresignGetURL(c.UserContext(), image.Key)
	if err != nil {
		log.Printf("get image: presign %s: %v", image.Key, err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to generate image URL",
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"data": ImageResponse{Image: *image, Url: url},
	})
}

func GetAllImages(c *fiber.Ctx, handlerService *handler.HandlerService) error {
	email, err := getEmailFromContext(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": err.Error(),
		})
	}

	pageInt, err := strconv.Atoi(c.Query("page"))
	if err != nil || pageInt < 1 {
		pageInt = DefaultPage
	}
	limitInt, err := strconv.Atoi(c.Query("limit"))
	if err != nil || limitInt < 1 {
		limitInt = DefaultLimit
	} else if limitInt > MaxLimit {
		limitInt = MaxLimit
	}

	total, err := handlerService.CountImages(email)
	if err != nil {
		log.Printf("get images: count for %s: %v", email, err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to retrieve images",
		})
	}

	images, err := handlerService.GetImages(email, (pageInt-1)*limitInt, limitInt)
	if err != nil {
		log.Printf("get images: list for %s: %v", email, err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to retrieve images",
		})
	}

	imgResponses := make([]ImageResponse, 0, len(images))
	for _, img := range images {
		url, err := handlerService.PresignGetURL(c.UserContext(), img.Key)
		if err != nil {
			log.Printf("get images: presign %s: %v", img.Key, err)
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"message": "Failed to generate image URLs",
			})
		}
		imgResponses = append(imgResponses, ImageResponse{Image: img, Url: url})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"data": imgResponses,
		"meta": fiber.Map{
			"page":  pageInt,
			"limit": limitInt,
			"total": total,
		},
	})
}

func DeleteImage(c *fiber.Ctx, handlerService *handler.HandlerService) error {
	image, err := loadImageFromId(c, handlerService)
	if err != nil {
		return err
	}

	if err := handlerService.DeleteImageRecord(image); err != nil {
		log.Printf("delete image %d: %v", image.Id, err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to delete image",
		})
	}
	if err := handlerService.DeleteImageObject(c.UserContext(), image.Key); err != nil {
		log.Printf("delete image: object %s: %v", image.Key, err)
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Image deleted successfully",
	})
}

type TransformRequest struct {
	Transformations imageproc.Transformations `json:"transformations"`
}

// TransformImage rewrites the stored image in place. The original bytes are
// replaced and cannot be recovered.
func TransformImage(c *fiber.Ctx, handlerService *handler.HandlerService) error {
	image, err := loadImageFromId(c, handlerService)
	if err != nil {
		return err
	}

	var req TransformRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid request body",
			"err":     err.Error(),
		})
	}
	if err := req.Transformations.Validate(); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": err.Error(),
		})
	}

	body, err := handlerService.DownloadImage(c.UserContext(), image.Key)
	if err != nil {
		log.Printf("transform image: download %s: %v", image.Key, err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to read the stored image",
		})
	}
	defer body.Close()

	// The watermark must be one of the caller's own images, so it goes through
	// the same ownership check as the target.
	var watermark io.Reader
	if wm := req.Transformations.Watermark; wm != nil {
		email, _ := getEmailFromContext(c)
		markImage, err := handlerService.GetImageFromId(wm.ImageId, email)
		if err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"message": "Watermark image not found",
			})
		}
		markBody, err := handlerService.DownloadImage(c.UserContext(), markImage.Key)
		if err != nil {
			log.Printf("transform image: download watermark %s: %v", markImage.Key, err)
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"message": "Failed to read the watermark image",
			})
		}
		defer markBody.Close()
		watermark = markBody
	}

	result, err := imageproc.Apply(body, image.ContentType, req.Transformations, watermark)
	if err != nil {
		// Apply only fails on input the caller controls: an unreadable source,
		// an out-of-bounds crop, or an unwritable target format.
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": err.Error(),
		})
	}

	// A format change makes the extension in the old key wrong, so the object
	// moves to a new key and the old one is deleted.
	oldKey := image.Key
	newKey := strings.TrimSuffix(oldKey, path.Ext(oldKey)) + result.Ext

	if err := handlerService.Upload(c.UserContext(), newKey, result.ContentType,
		bytes.NewReader(result.Data)); err != nil {
		log.Printf("transform image: put object %s: %v", newKey, err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to store the transformed image",
		})
	}

	image.Key = newKey
	image.ContentType = result.ContentType
	image.Size = int64(len(result.Data))
	if err := handlerService.UpdateImageRecord(image); err != nil {
		log.Printf("transform image: update record %d: %v", image.Id, err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to update the image record",
		})
	}

	if newKey != oldKey {
		// The new object and the row are already consistent, so a failure here
		// only leaves an orphan object behind. Log it, do not fail the request.
		if err := handlerService.DeleteImageObject(c.UserContext(), oldKey); err != nil {
			log.Printf("transform image: delete old object %s: %v", oldKey, err)
		}
	}

	url, err := handlerService.PresignGetURL(c.UserContext(), image.Key)
	if err != nil {
		log.Printf("transform image: presign %s: %v", image.Key, err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to generate image URL",
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Image transformed successfully",
		"data":    ImageResponse{Image: *image, Url: url},
	})
}
