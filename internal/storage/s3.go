package storage

import (
	"context"
	"io"
	"strings"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/minio/minio-go/v7/pkg/s3utils"

	"github.com/oartemiy/synapse/internal/config"
)

const (
	s3Prefix   = "synapse/"
	s3PartSize = 8 * 1024 * 1024
)

// S3 stores immutable objects in a private S3-compatible bucket.
type S3 struct {
	client *minio.Core
	bucket string
}

func NewS3(cfg config.S3Storage) (*S3, error) {
	if err := s3utils.CheckValidBucketNameStrict(cfg.Bucket); err != nil {
		return nil, err
	}
	client, err := minio.NewCore(cfg.URL.Host, &minio.Options{
		Creds:        credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""),
		Secure:       cfg.URL.Scheme == "https",
		Region:       cfg.Region,
		BucketLookup: minio.BucketLookupPath,
	})
	if err != nil {
		return nil, err
	}
	return &S3{client: client, bucket: cfg.Bucket}, nil
}

func (s *S3) Put(ctx context.Context, key string, source io.Reader) error {
	if !objectKey.MatchString(key) {
		return errKey
	}
	// Content length is unknown until the application consumes the multipart form.
	// Stream sequential parts with bounded memory and require a new object key.
	opts := minio.PutObjectOptions{ContentType: "application/octet-stream", PartSize: s3PartSize}
	opts.SetMatchETagExcept("*")
	_, err := s.client.Client.PutObject(ctx, s.bucket, s3Prefix+key, source, -1, opts)
	return err
}

func (s *S3) Open(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	if !objectKey.MatchString(key) {
		return nil, 0, errKey
	}
	content, info, _, err := s.client.GetObject(ctx, s.bucket, s3Prefix+key, minio.GetObjectOptions{})
	return content, info.Size, err
}

func (s *S3) Delete(ctx context.Context, key string) error {
	if !objectKey.MatchString(key) {
		return errKey
	}
	return s.client.RemoveObject(ctx, s.bucket, s3Prefix+key, minio.RemoveObjectOptions{})
}

// Check lists only this application's namespace. Stop writers before removing
// unreferenced objects. Complete the listing before applying any deletions.
func (s *S3) Check(ctx context.Context, keys []string, apply bool, report func(Finding)) error {
	expected := make(map[string]bool, len(keys))
	for _, key := range keys {
		expected[key] = true
	}
	var unreferenced []string
	for object := range s.client.ListObjectsIter(ctx, s.bucket, minio.ListObjectsOptions{Prefix: s3Prefix, Recursive: true}) {
		if object.Err != nil {
			return object.Err
		}
		key := strings.TrimPrefix(object.Key, s3Prefix)
		if !objectKey.MatchString(key) {
			continue
		}
		if expected[key] {
			delete(expected, key)
			continue
		}
		report(Finding{Kind: "unreferenced", Key: key})
		if apply {
			unreferenced = append(unreferenced, key)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, key := range keys {
		if expected[key] {
			report(Finding{Kind: "missing", Key: key})
		}
	}
	for _, key := range unreferenced {
		if err := s.Delete(ctx, key); err != nil {
			return err
		}
	}
	return nil
}
