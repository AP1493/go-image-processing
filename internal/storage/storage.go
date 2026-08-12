package storage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

const defaultPresignTTL = 15 * time.Minute

type S3Storage struct {
	Client     *s3.Client
	Presign    *s3.PresignClient
	Bucket     string
	PresignTTL time.Duration
}

func NewS3Storage(ctx context.Context) (*S3Storage, error) {
	bucket := os.Getenv("S3_BUCKET")
	if bucket == "" {
		return nil, errors.New("S3_BUCKET is not set")
	}
	region := os.Getenv("AWS_REGION")
	if region == "" {
		return nil, errors.New("AWS_REGION is not set")
	}

	presignTTL := defaultPresignTTL
	if raw := os.Getenv("S3_PRESIGN_TTL"); raw != "" {
		ttl, err := time.ParseDuration(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid S3_PRESIGN_TTL %q: %w", raw, err)
		}
		presignTTL = ttl
	}

	cfg, err := config.LoadDefaultConfig(ctx, config.WithRegion(region))
	if err != nil {
		return nil, err
	}
	client := s3.NewFromConfig(cfg)

	// Manual ping to check if the bucket exists and is accessible
	if _, err := client.HeadBucket(ctx, &s3.HeadBucketInput{
		Bucket: aws.String(bucket),
	}); err != nil {
		return nil, err
	}

	return &S3Storage{
		Client:     client,
		Presign:    s3.NewPresignClient(client),
		Bucket:     bucket,
		PresignTTL: presignTTL,
	}, nil
}
