package storage

import (
	"context"
	"errors"
	"io"
	"path"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	"luminavault/backend/internal/domain"
)

type S3Driver struct {
	client              *s3.Client
	bucket, prefix, cdn string
	cdnStripPrefix      bool
}

func newS3(config map[string]any) (domain.StorageDriver, error) {
	bucket := setting(config, "bucket")
	id, secret := setting(config, "access_key_id"), setting(config, "secret_access_key")
	if bucket == "" || id == "" || secret == "" {
		return nil, errors.New("S3 requires bucket and access credentials")
	}
	region := setting(config, "region")
	if region == "" {
		region = "auto"
	}
	pathStyle, _ := config["use_path_style"].(bool)
	opts := s3.Options{
		Credentials: credentials.NewStaticCredentialsProvider(id, secret, ""),
		Region:      region, UsePathStyle: pathStyle,
		// Some compatible providers do not support AWS chunked checksum trailers.
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
	}
	if base := setting(config, "endpoint"); base != "" {
		if !httpURL(base) || strings.Contains(base, "?") {
			return nil, errors.New("invalid S3 endpoint")
		}
		opts.BaseEndpoint = &base
	}
	prefix, err := prefixPath(setting(config, "prefix"))
	if err != nil {
		return nil, err
	}
	cdn := strings.TrimRight(setting(config, "public_cdn_url"), "/")
	if cdn != "" && (!httpURL(cdn) || strings.Contains(cdn, "?")) {
		return nil, errors.New("invalid S3 CDN URL")
	}
	cdnStripPrefix, _ := config["cdn_strip_prefix"].(bool)
	return &S3Driver{
		client:         s3.New(opts),
		bucket:         bucket,
		prefix:         prefix,
		cdn:            cdn,
		cdnStripPrefix: cdnStripPrefix,
	}, nil
}

func (*S3Driver) Type() domain.EndpointType { return domain.EndpointS3 }

func (d *S3Driver) key(name string) (*string, error) {
	name, err := relative(name)
	if err != nil {
		return nil, err
	}
	return aws.String(path.Join(d.prefix, name)), nil
}

// Sign the request without rewinding or buffering a non-seekable upload.
func streamPayload(o *s3.Options) {
	o.APIOptions = append(o.APIOptions, v4.SwapComputePayloadSHA256ForUnsignedPayloadMiddleware)
}

func (d *S3Driver) Put(ctx context.Context, name string, r io.Reader, size int64, contentType string) error {
	key, err := d.key(name)
	if err != nil {
		return err
	}
	if size < 0 {
		return errors.New("S3 upload requires a known size")
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	if size > 5<<30 {
		// Bound the part list to 10,000 entries, even for large video archives.
		partSize := max(int64(64<<20), (size-1)/10000+1)
		return d.multipart(ctx, key, r, size, partSize, contentType)
	}
	_, err = d.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: &d.bucket, Key: key, Body: r, ContentLength: &size, ContentType: &contentType,
	}, streamPayload)
	return err
}

// Each part is streamed once. No part-sized buffer or rewind is needed.
func (d *S3Driver) multipart(ctx context.Context, key *string, r io.Reader, size, partSize int64, contentType string) error {
	upload, err := d.client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{
		Bucket: &d.bucket, Key: key, ContentType: &contentType,
	})
	if err != nil {
		return err
	}
	complete := false
	defer func() {
		if !complete {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
			defer cancel()
			_, _ = d.client.AbortMultipartUpload(cleanup, &s3.AbortMultipartUploadInput{
				Bucket: &d.bucket, Key: key, UploadId: upload.UploadId,
			})
		}
	}()
	var parts []types.CompletedPart
	for size > 0 {
		n := min(size, partSize)
		num := int32(len(parts) + 1)
		part, err := d.client.UploadPart(ctx, &s3.UploadPartInput{
			Bucket: &d.bucket, Key: key, UploadId: upload.UploadId, PartNumber: &num,
			Body: io.LimitReader(r, n), ContentLength: &n,
		}, streamPayload)
		if err != nil {
			return err
		}
		parts = append(parts, types.CompletedPart{PartNumber: &num, ETag: part.ETag})
		size -= n
	}
	_, err = d.client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket: &d.bucket, Key: key, UploadId: upload.UploadId,
		MultipartUpload: &types.CompletedMultipartUpload{Parts: parts},
	})
	complete = err == nil
	return err
}

func (d *S3Driver) get(ctx context.Context, name string, span *string) (*s3.GetObjectOutput, error) {
	key, err := d.key(name)
	if err != nil {
		return nil, err
	}
	return d.client.GetObject(ctx, &s3.GetObjectInput{Bucket: &d.bucket, Key: key, Range: span})
}

func (d *S3Driver) Open(ctx context.Context, name string) (io.ReadCloser, error) {
	out, err := d.get(ctx, name, nil)
	if err != nil {
		return nil, err
	}
	return out.Body, nil
}

func (d *S3Driver) OpenRange(ctx context.Context, name string, start, end int64) (io.ReadCloser, int64, error) {
	span, err := rangeHeader(start, end)
	if err != nil {
		return nil, -1, err
	}
	out, err := d.get(ctx, name, &span)
	if err != nil {
		return nil, -1, err
	}
	total, err := rangeTotal(aws.ToString(out.ContentRange), start, end)
	if err != nil {
		out.Body.Close()
		return nil, -1, err
	}
	return out.Body, total, nil
}

func (d *S3Driver) Stat(ctx context.Context, name string) (*domain.StorageObjectInfo, error) {
	key, err := d.key(name)
	if err != nil {
		return nil, err
	}
	out, err := d.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &d.bucket, Key: key})
	if err != nil {
		var status interface{ HTTPStatusCode() int }
		if errors.As(err, &status) && status.HTTPStatusCode() == 404 {
			return &domain.StorageObjectInfo{Path: name}, nil
		}
		return nil, err
	}
	return &domain.StorageObjectInfo{Path: name, Exists: true, Size: aws.ToInt64(out.ContentLength),
		ContentType: aws.ToString(out.ContentType), ETag: aws.ToString(out.ETag), ModTime: aws.ToTime(out.LastModified)}, nil
}

func (d *S3Driver) Delete(ctx context.Context, name string) error {
	key, err := d.key(name)
	if err != nil {
		return err
	}
	_, err = d.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &d.bucket, Key: key})
	return err
}

func (d *S3Driver) PresignGet(ctx context.Context, name string, ttl time.Duration) (string, bool, error) {
	key, err := d.key(name)
	if err != nil {
		return "", false, err
	}
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	out, err := s3.NewPresignClient(d.client).PresignGetObject(ctx,
		&s3.GetObjectInput{Bucket: &d.bucket, Key: key},
		func(o *s3.PresignOptions) { o.Expires = ttl })
	if err != nil {
		return "", false, err
	}
	return out.URL, true, nil
}

func (d *S3Driver) PublicURL(name string) (string, bool) {
	name, err := relative(name)
	if err != nil || d.cdn == "" {
		return "", false
	}
	rel := name
	if !d.cdnStripPrefix {
		rel = path.Join(d.prefix, name)
	}
	return d.cdn + "/" + escapedPath(rel), true
}

func (d *S3Driver) Ping(ctx context.Context) error {
	_, err := d.client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{
		Bucket: &d.bucket, Prefix: &d.prefix, MaxKeys: aws.Int32(1),
	})
	return err
}
