// Package blob 提供相同语义的私有小文件存储。对象键由服务端生成，原文件名不入路径。
package blob

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/credentials"
	"github.com/aws/aws-sdk-go/aws/request"
	"github.com/aws/aws-sdk-go/aws/session"
	"github.com/aws/aws-sdk-go/service/s3"
)

const MaxBytes = 4 << 20

type Store interface {
	Put(ctx context.Context, key string, data []byte) error
	Get(ctx context.Context, key string) ([]byte, error)
	Delete(ctx context.Context, key string) error
}

var validKey = regexp.MustCompile(`^[a-zA-Z0-9_-]{16,96}$`)
var ErrInvalid = errors.New("文件标识或大小无效")

type Local struct{ dir string }

func NewLocal(dir string) (*Local, error) {
	if dir == "" {
		return nil, ErrInvalid
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(abs, 0700); err != nil {
		return nil, err
	}
	if info, e := os.Lstat(abs); e != nil || !info.IsDir() {
		return nil, ErrInvalid
	}
	return &Local{abs}, nil
}
func read(r io.ReadCloser) ([]byte, error) {
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, MaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > MaxBytes {
		return nil, ErrInvalid
	}
	return b, nil
}
func (d *Local) Put(ctx context.Context, key string, data []byte) error {
	if !validKey.MatchString(key) || len(data) > MaxBytes {
		return ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	path := filepath.Join(d.dir, key)
	f, err := os.CreateTemp(d.dir, ".upload-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	// 同目录硬链接保证读者看不到部分内容，且不会覆盖已存在的键。
	return os.Link(f.Name(), path)
}
func (d *Local) Get(ctx context.Context, key string) ([]byte, error) {
	if !validKey.MatchString(key) {
		return nil, ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path := filepath.Join(d.dir, key)
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, ErrInvalid
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if current, e := f.Stat(); e != nil || !os.SameFile(current, info) {
		f.Close()
		return nil, ErrInvalid
	}
	return read(f)
}
func (d *Local) Delete(ctx context.Context, key string) error {
	if !validKey.MatchString(key) {
		return ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	err := os.Remove(filepath.Join(d.dir, key))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

type S3 struct {
	client *s3.S3
	bucket string
}

func NewS3(endpoint, bucket, region, access, secret string) (*S3, error) {
	cfg, err := (Options{Driver: "s3", Endpoint: endpoint, Bucket: bucket, Region: region, AccessKey: access, SecretKey: secret}).normalized()
	if err != nil {
		return nil, err
	}
	return newS3(cfg)
}
func newS3(o Options) (*S3, error) {
	sess, err := session.NewSession(&aws.Config{Credentials: credentials.NewStaticCredentials(o.AccessKey, o.SecretKey, ""), Endpoint: aws.String(o.Endpoint), Region: aws.String(o.Region), S3ForcePathStyle: aws.Bool(true), HTTPClient: objectHTTP(nil), MaxRetries: aws.Int(0)})
	if err != nil {
		return nil, ErrOptions
	}
	return &S3{s3.New(sess), o.Bucket}, nil
}
func (s *S3) Put(ctx context.Context, key string, data []byte) error {
	if !validKey.MatchString(key) || len(data) > MaxBytes {
		return ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := s.client.PutObjectWithContext(ctx, &s3.PutObjectInput{Bucket: &s.bucket, Key: aws.String("files/" + key), Body: bytes.NewReader(data), ContentType: aws.String("application/octet-stream")}, request.WithSetRequestHeaders(map[string]string{"If-None-Match": "*"}))
	return objectError(ctx, err)
}
func (s *S3) Get(ctx context.Context, key string) ([]byte, error) {
	if !validKey.MatchString(key) {
		return nil, ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r, err := s.client.GetObjectWithContext(ctx, &s3.GetObjectInput{Bucket: &s.bucket, Key: aws.String("files/" + key)})
	if err != nil {
		return nil, objectError(ctx, err)
	}
	data, err := read(r.Body)
	return data, objectError(ctx, err)
}
func (s *S3) Delete(ctx context.Context, key string) error {
	if !validKey.MatchString(key) {
		return ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := s.client.DeleteObjectWithContext(ctx, &s3.DeleteObjectInput{Bucket: &s.bucket, Key: aws.String("files/" + key)})
	return objectError(ctx, err)
}
