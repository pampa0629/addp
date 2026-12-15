// Package s3 adapts a deployment-owned S3 endpoint to a platform object area.
package s3

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"time"

	"github.com/addp/common/contentio"
	"github.com/addp/common/infra/objectstore"
	sdk "github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/minio/minio-go/v7/pkg/s3utils"
)

type Config struct {
	Endpoint, AccessKey, SecretKey string
	UseSSL                         bool
}

type areaStore struct {
	client *sdk.Client
	bucket string
}

func Bind(ctx context.Context, area, bucket string, cfg Config) (objectstore.ContentArea, error) {
	if err := s3utils.CheckValidBucketNameStrict(bucket); err != nil {
		return nil, fmt.Errorf("object area %q: invalid S3 bucket %q: %w", area, bucket, err)
	}
	client, err := sdk.New(cfg.Endpoint, &sdk.Options{
		Creds: credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""), Secure: cfg.UseSSL,
	})
	if err != nil {
		return nil, fmt.Errorf("object area %q, bucket %q: %w", area, bucket, err)
	}
	// Preserve non-file functionality and the binding while storage recovers.
	exists, err := client.BucketExists(ctx, bucket)
	if err != nil {
		log.Printf("object area %q, S3 bucket %q: startup check failed: %v", area, bucket, err)
	} else if !exists {
		log.Printf("object area %q, S3 bucket %q: bucket missing", area, bucket)
	}
	return New(client, bucket), nil
}

// RequireNoBucketPolicy accepts the private, identity-based configuration
// provisioned by the Infra initializer. Do not infer it from bucket existence.
func (s *areaStore) RequireNoBucketPolicy(ctx context.Context) error {
	policy, err := s.client.GetBucketPolicy(ctx, s.bucket)
	if err != nil {
		return fmt.Errorf("verify private bucket policy: %w", err)
	}
	if policy != "" {
		return errors.New("expected a dedicated bucket without a bucket policy")
	}
	return nil
}

// Create uploads a bounded object with a server-side no-overwrite condition.
// Use a single PUT so the condition applies to the commit itself.
func (s *areaStore) Create(ctx context.Context, key string, body io.Reader, size int64, mediaType string) error {
	if size < 0 || size > 5<<30 {
		return fmt.Errorf("conditional create requires a known single PUT size")
	}
	opts := sdk.PutObjectOptions{ContentType: mediaType, DisableMultipart: true}
	opts.SetMatchETagExcept("*")
	_, err := s.client.PutObject(ctx, s.bucket, key, body, size, opts)
	return err
}

func (s *areaStore) Put(ctx context.Context, key string, body io.Reader, size int64, mediaType string) error {
	opts := sdk.PutObjectOptions{ContentType: mediaType}
	if size < 0 {
		return s.putStream(ctx, key, body, opts)
	}
	_, err := s.client.PutObject(ctx, s.bucket, key, body, size, opts)
	return err
}

// Grow parts only for long streams. At 10,000 parts the cumulative capacity
// exceeds 5 TiB without reserving the SDK's 528 MiB for every unknown length.
func streamPartSize(index int) int {
	return min((8<<20)<<min(index/512, 7), 768<<20)
}

func (s *areaStore) putStream(ctx context.Context, key string, body io.Reader, opts sdk.PutObjectOptions) (err error) {
	const maxSize int64 = 5 << 40
	core := sdk.Core{Client: s.client}
	var buf bytes.Buffer
	var parts []sdk.CompletePart
	var uploadID string
	var written int64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		limit := int(min(int64(streamPartSize(len(parts))), maxSize-written))
		// Keep a single lookahead byte. Only EOF terminates a successful read,
		// including for a short final part. In particular propagate ErrUnexpectedEOF.
		if _, err := io.Copy(&buf, io.LimitReader(body, int64(limit+1-buf.Len()))); err != nil {
			return err
		}
		last := buf.Len() <= limit
		if uploadID == "" {
			if last {
				_, err = s.client.PutObject(ctx, s.bucket, key, bytes.NewReader(buf.Bytes()), int64(buf.Len()), opts)
				return err
			}
			uploadID, err = core.NewMultipartUpload(ctx, s.bucket, key, opts)
			if err != nil {
				return err
			}
			defer func() {
				if err != nil {
					cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
					defer cancel()
					if abortErr := core.AbortMultipartUpload(cleanup, s.bucket, key, uploadID); abortErr != nil {
						err = errors.Join(err, fmt.Errorf("abort multipart upload: %w", abortErr))
					}
				}
			}()
		}
		n := min(limit, buf.Len())
		if !last && written+int64(n) == maxSize {
			return fmt.Errorf("object exceeds 5 TiB")
		}
		id := len(parts) + 1
		part, err := core.PutObjectPart(ctx, s.bucket, key, uploadID, id, bytes.NewReader(buf.Bytes()[:n]), int64(n), sdk.PutObjectPartOptions{})
		if err != nil {
			return err
		}
		parts = append(parts, sdk.CompletePart{PartNumber: id, ETag: part.ETag})
		written += int64(n)
		if last {
			_, err = core.CompleteMultipartUpload(ctx, s.bucket, key, uploadID, parts, opts)
			return err
		}
		next := buf.Bytes()[n]
		buf.Reset()
		buf.WriteByte(next)
	}
}

func (s *areaStore) Stat(ctx context.Context, key string) (*contentio.Stat, error) {
	info, err := s.client.StatObject(ctx, s.bucket, key, sdk.StatObjectOptions{})
	if sdk.ToErrorResponse(err).Code == "NoSuchKey" {
		return nil, contentio.ErrContentNotFound
	}
	if err != nil {
		return nil, err
	}
	return &contentio.Stat{Ref: contentio.NewRef(key, contentio.RoleMain), Exists: true, Size: info.Size, ContentType: info.ContentType, ModifiedAt: &info.LastModified}, nil
}

func (s *areaStore) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	return s.client.GetObject(ctx, s.bucket, key, sdk.GetObjectOptions{})
}

func (s *areaStore) Delete(ctx context.Context, key string) error {
	return s.client.RemoveObject(ctx, s.bucket, key, sdk.RemoveObjectOptions{})
}

func (s *areaStore) OpenRange(ctx context.Context, key string, offset, length int64) (io.ReadCloser, error) {
	opts := sdk.GetObjectOptions{}
	end := int64(-1)
	if length > 0 {
		end = offset + length - 1
	}
	if err := opts.SetRange(offset, end); err != nil {
		return nil, err
	}
	return s.client.GetObject(ctx, s.bucket, key, opts)
}
func (s *areaStore) List(ctx context.Context, prefix string) ([]contentio.Ref, error) {
	var refs []contentio.Ref
	for o := range s.client.ListObjects(ctx, s.bucket, sdk.ListObjectsOptions{Prefix: prefix, Recursive: true}) {
		if o.Err != nil {
			return nil, o.Err
		}
		refs = append(refs, contentio.NewRef(o.Key, contentio.RoleMain))
	}
	return refs, ctx.Err()
}

// New wraps an existing client for callers that already own its transport settings.
func New(client *sdk.Client, bucket string) objectstore.ContentArea {
	return &areaStore{client: client, bucket: bucket}
}
