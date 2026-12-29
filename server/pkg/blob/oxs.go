package blob

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// OpenObject 在不改变启动配置的前提下，为按节点选择的存储接入更多服务。
// 自定义端点只能来自服务端部署配置。七牛和 R2 使用各自的 S3 兼容接口。
func OpenObject(o Options) (Store, error) {
	switch o.Driver {
	case "minio":
		if o.Endpoint == "" {
			return nil, ErrOptions
		}
		if o.Region == "" {
			o.Region = "us-east-1"
		}
		o.Driver = "s3"
	case "qiniu":
		if o.Endpoint == "" {
			o.Endpoint = "https://s3." + o.Region + ".qiniucs.com"
		}
		o.Driver = "s3"
	case "r2":
		if o.Endpoint == "" || o.Region != "" && o.Region != "auto" {
			return nil, ErrOptions
		}
		o.Region, o.Driver = "auto", "s3"
	case "obs":
		return newOBS(o, nil)
	}
	return o.Open()
}

// OBS 使用桶域名和原生请求签名。固定对象前缀和安全键无需处理自定义路径、查询串。
type obsStore struct {
	client *http.Client
	cfg    Options
}

func newOBS(o Options, rt http.RoundTripper) (Store, error) {
	if o.Endpoint == "" {
		o.Endpoint = "https://obs." + o.Region + ".myhuaweicloud.com"
	}
	o.Driver = "s3" // 复用私有桶名、区域、密钥和 HTTPS 地址校验
	cfg, err := o.normalized()
	if err != nil || strings.Contains(cfg.Bucket, ".") {
		return nil, ErrOptions
	}
	u, _ := url.Parse(cfg.Endpoint)
	u.Host = cfg.Bucket + "." + u.Host
	cfg.Endpoint = u.String()
	return &obsStore{objectHTTP(rt), cfg}, nil
}
func (s *obsStore) do(ctx context.Context, method, key string, data []byte) ([]byte, error) {
	if !validKey.MatchString(key) || len(data) > MaxBytes {
		return nil, ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path := "/files/" + key
	req, err := http.NewRequestWithContext(ctx, method, s.cfg.Endpoint+path, bytes.NewReader(data))
	if err != nil {
		return nil, ErrOptions
	}
	req.Header.Set("Date", time.Now().UTC().Format(http.TimeFormat))
	headers := ""
	if method == http.MethodPut {
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("x-obs-forbid-overwrite", "true")
		headers = "x-obs-forbid-overwrite:true\n"
	}
	canonical := method + "\n\n" + req.Header.Get("Content-Type") + "\n" + req.Header.Get("Date") + "\n" + headers + "/" + s.cfg.Bucket + path
	mac := hmac.New(sha1.New, []byte(s.cfg.SecretKey))
	_, _ = io.WriteString(mac, canonical)
	req.Header.Set("Authorization", "OBS "+s.cfg.AccessKey+":"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, objectError(ctx, err)
	}
	if method == http.MethodGet && resp.StatusCode == http.StatusOK {
		b, err := read(resp.Body)
		return b, objectError(ctx, err)
	}
	defer resp.Body.Close()
	if method == http.MethodDelete && resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if method == http.MethodGet || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, ErrRemote
	}
	return nil, nil
}
func (s *obsStore) Put(ctx context.Context, key string, data []byte) error {
	_, err := s.do(ctx, http.MethodPut, key, data)
	return err
}
func (s *obsStore) Get(ctx context.Context, key string) ([]byte, error) {
	return s.do(ctx, http.MethodGet, key, nil)
}
func (s *obsStore) Delete(ctx context.Context, key string) error {
	_, err := s.do(ctx, http.MethodDelete, key, nil)
	return err
}
