package handler

import (
	"context"
	"io"

	"github.com/AP1493/go-image-processing/internal/models"
	"github.com/AP1493/go-image-processing/internal/storage"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"gorm.io/gorm"
)

type HandlerService struct {
	db      *gorm.DB
	storage *storage.S3Storage
}

func NewHandlerService(db *gorm.DB, s3Storage *storage.S3Storage) *HandlerService {
	return &HandlerService{db: db, storage: s3Storage}
}

func (h *HandlerService) CreateUser(data *models.User) error {
	return h.db.Create(data).Error
}

func (h *HandlerService) GetUserByEmail(email string) (*models.User, error) {
	var user models.User
	err := h.db.Where("email = ?", email).First(&user).Error
	return &user, err
}

func (h *HandlerService) GetUserById(id uint) (*models.User, error) {
	var user models.User
	err := h.db.Find(&user, id).Error
	return &user, err
}

func (h *HandlerService) DeleteUserByEmail(email string) error {
	err := h.db.Where("email = ?", email).Delete(&models.User{}).Error
	return err
}

func (h *HandlerService) GetAllUser() ([]models.User, error) {
	var users []models.User
	err := h.db.Find(&users).Error
	return users, err
}

func (h *HandlerService) UpdateUser(email string, data models.User) error {
	return h.db.Where("email = ?", email).Updates(data).Error

}

func (h *HandlerService) Upload(ctx context.Context, key string, contentType string, file io.Reader) error {
	_, err := h.storage.Client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(h.storage.Bucket),
		Key:         aws.String(key),
		Body:        file,
		ContentType: aws.String(contentType),
	})
	return err
}

func (h *HandlerService) CreateImageRecord(image *models.Image) error {
	return h.db.Create(image).Error
}

func (h *HandlerService) PresignGetURL(ctx context.Context, key string) (string, error) {
	req, err := h.storage.Presign.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(h.storage.Bucket),
		Key:    aws.String(key),
	}, s3.WithPresignExpires(h.storage.PresignTTL))
	if err != nil {
		return "", err
	}
	return req.URL, nil
}

func (h *HandlerService) GetImageFromId(id int, email string) (*models.Image, error) {
	var img models.Image
	err := h.db.Where("id = ? AND user_email = ?", id, email).First(&img).Error
	return &img, err
}

func (h *HandlerService) GetImages(email string, offset, limit int) ([]models.Image, error) {
	var imgs []models.Image
	err := h.db.Where("user_email = ?", email).
		Order("created_at DESC, id DESC").
		Offset(offset).Limit(limit).
		Find(&imgs).Error
	return imgs, err
}

func (h *HandlerService) CountImages(email string) (int64, error) {
	var total int64
	err := h.db.Model(&models.Image{}).Where("user_email = ?", email).Count(&total).Error
	return total, err
}

// DownloadImage returns the object body. The caller must close it.
func (h *HandlerService) DownloadImage(ctx context.Context, key string) (io.ReadCloser, error) {
	out, err := h.storage.Client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(h.storage.Bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return nil, err
	}
	return out.Body, nil
}

func (h *HandlerService) DeleteImageObject(ctx context.Context, key string) error {
	_, err := h.storage.Client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(h.storage.Bucket),
		Key:    aws.String(key),
	})
	return err
}

func (h *HandlerService) UpdateImageRecord(image *models.Image) error {
	return h.db.Save(image).Error
}

func (h *HandlerService) DeleteImageRecord(image *models.Image) error {
	return h.db.Delete(image).Error
}
