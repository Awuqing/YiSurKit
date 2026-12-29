package blob

import (
	"bytes"
	"context"
	"io"
	"log"
	"net/http"
	"net/url"

	"github.com/aliyun/aliyun-oss-go-sdk/oss"
	"github.com/tencentyun/cos-go-sdk-v5"
)

type OSS struct{ bucket *oss.Bucket }

// NewOSS 使用 OSS 地区 endpoint，SDK 自动将 bucket 拼在域名前。
func NewOSS(endpoint, bucket, region, access, secret string) (*OSS, error) {
	cfg, err := (Options{Driver: "oss", Endpoint: endpoint, Bucket: bucket, Region: region, AccessKey: access, SecretKey: secret}).normalized()
	if err != nil {
		return nil, err
	}
	return newOSS(cfg, nil)
}

func newOSS(o Options, transport http.RoundTripper) (*OSS, error) {
	client, err := oss.New(o.Endpoint, o.AccessKey, o.SecretKey, oss.AuthVersion(oss.AuthV4), oss.Region(o.Region),
		oss.HTTPClient(objectHTTP(transport)), oss.SetLogger(log.New(io.Discard, "", 0)))
	if err != nil {
		return nil, ErrOptions
	}
	b, err := client.Bucket(o.Bucket)
	if err != nil {
		return nil, ErrOptions
	}
	return &OSS{bucket: b}, nil
}

func (s *OSS) Put(ctx context.Context, key string, data []byte) error {
	if !validKey.MatchString(key) || len(data) > MaxBytes {
		return ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	err := s.bucket.PutObject("files/"+key, bytes.NewReader(data), oss.WithContext(ctx), oss.ContentType("application/octet-stream"), oss.ForbidOverWrite(true))
	return objectError(ctx, err)
}
func (s *OSS) Get(ctx context.Context, key string) ([]byte, error) {
	if !validKey.MatchString(key) {
		return nil, ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	body, err := s.bucket.GetObject("files/"+key, oss.WithContext(ctx))
	if err != nil {
		return nil, objectError(ctx, err)
	}
	data, err := read(body)
	return data, objectError(ctx, err)
}
func (s *OSS) Delete(ctx context.Context, key string) error {
	if !validKey.MatchString(key) {
		return ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return objectError(ctx, s.bucket.DeleteObject("files/"+key, oss.WithContext(ctx)))
}

type COS struct{ client *cos.Client }

// NewCOS 接受带 APPID 的完整 bucket 名称。endpoint 为空时据此拼接区域域名。
func NewCOS(endpoint, bucket, region, access, secret string) (*COS, error) {
	cfg, err := (Options{Driver: "cos", Endpoint: endpoint, Bucket: bucket, Region: region, AccessKey: access, SecretKey: secret}).normalized()
	if err != nil {
		return nil, err
	}
	return newCOS(cfg, nil)
}
func newCOS(o Options, transport http.RoundTripper) (*COS, error) {
	u, err := url.Parse(o.Endpoint)
	if err != nil {
		return nil, ErrOptions
	}
	auth := &cos.AuthorizationTransport{SecretID: o.AccessKey, SecretKey: o.SecretKey, Transport: transport}
	client := cos.NewClient(&cos.BaseURL{BucketURL: u}, objectHTTP(auth))
	client.Conf.RetryOpt.Count = 1
	return &COS{client: client}, nil
}
func (s *COS) Put(ctx context.Context, key string, data []byte) error {
	if !validKey.MatchString(key) || len(data) > MaxBytes {
		return ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	headers := http.Header{}
	headers.Set("x-cos-forbid-overwrite", "true")
	_, err := s.client.Object.Put(ctx, "files/"+key, bytes.NewReader(data), &cos.ObjectPutOptions{
		ObjectPutHeaderOptions: &cos.ObjectPutHeaderOptions{ContentType: "application/octet-stream", XOptionHeader: &headers},
	})
	return objectError(ctx, err)
}
func (s *COS) Get(ctx context.Context, key string) ([]byte, error) {
	if !validKey.MatchString(key) {
		return nil, ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r, err := s.client.Object.Get(ctx, "files/"+key, nil)
	if err != nil {
		return nil, objectError(ctx, err)
	}
	data, err := read(r.Body)
	return data, objectError(ctx, err)
}
func (s *COS) Delete(ctx context.Context, key string) error {
	if !validKey.MatchString(key) {
		return ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := s.client.Object.Delete(ctx, "files/"+key)
	return objectError(ctx, err)
}
