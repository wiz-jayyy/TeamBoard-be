// Package storage stores files in S3-compatible object storage: SeaweedFS
// locally, Cloudflare R2 (or AWS S3) in production.
//
// Files never pass through the API. The API hands the browser a short-lived
// presigned URL and the browser uploads/downloads directly to/from storage.
package storage

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

type Storage struct {
	client  *s3.Client        // talks to storage from inside the API's network
	presign *s3.PresignClient // signs URLs with the public endpoint the browser can reach
	bucket  string
	ready   atomic.Bool
}

type Config struct {
	Endpoint, PublicEndpoint, Region, Bucket, AccessKey, SecretKey string
}

func New(cfg Config) *Storage {
	newClient := func(endpoint string) *s3.Client {
		return s3.New(s3.Options{
			Region:       cfg.Region,
			BaseEndpoint: aws.String(endpoint),
			Credentials:  credentials.NewStaticCredentialsProvider(cfg.AccessKey, cfg.SecretKey, ""),
			UsePathStyle: true, // http://host/bucket/key, which SeaweedFS and R2 both support
		})
	}
	return &Storage{
		client:  newClient(cfg.Endpoint),
		presign: s3.NewPresignClient(newClient(cfg.PublicEndpoint)),
		bucket:  cfg.Bucket,
	}
}

// EnsureBucket creates the bucket if it does not exist yet (handy locally).
// It is retried on first use if storage was not reachable at startup.
func (s *Storage) EnsureBucket(ctx context.Context) error {
	if s.ready.Load() {
		return nil
	}
	_, err := s.client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: &s.bucket})
	var notFound *types.NotFound
	var apiErr smithy.APIError
	switch {
	case errors.As(err, &notFound):
		// Only create the bucket when storage says it doesn't exist (local dev).
		_, err = s.client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: &s.bucket})
		var owned *types.BucketAlreadyOwnedByYou
		if errors.As(err, &owned) {
			err = nil
		}
	case errors.As(err, &apiErr):
		// Storage answered but refused (e.g. 403): production tokens are often
		// limited to objects in one bucket and can't inspect the bucket itself.
		// The bucket exists, so carry on; real problems show up on upload.
		err = nil
	}
	if err == nil {
		s.ready.Store(true)
	}
	return err
}

func (s *Storage) PresignPut(ctx context.Context, key, contentType string, ttl time.Duration) (string, error) {
	if err := s.EnsureBucket(ctx); err != nil {
		return "", fmt.Errorf("file storage unavailable: %w", err)
	}
	req, err := s.presign.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket:      &s.bucket,
		Key:         &key,
		ContentType: &contentType,
	}, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", err
	}
	return req.URL, nil
}

func (s *Storage) PresignGet(ctx context.Context, key, fileName string, ttl time.Duration) (string, error) {
	disposition := fmt.Sprintf("attachment; filename=%q", fileName)
	req, err := s.presign.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket:                     &s.bucket,
		Key:                        &key,
		ResponseContentDisposition: &disposition,
	}, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", err
	}
	return req.URL, nil
}

// Size returns the stored object's size, to verify what was really uploaded.
func (s *Storage) Size(ctx context.Context, key string) (int64, error) {
	out, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &s.bucket, Key: &key})
	if err != nil {
		return 0, err
	}
	return aws.ToInt64(out.ContentLength), nil
}

func (s *Storage) Delete(ctx context.Context, key string) error {
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &s.bucket, Key: &key})
	return err
}
