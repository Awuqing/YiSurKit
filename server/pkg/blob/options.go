package blob

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

type Options struct {
	Driver    string
	Dir       string `json:"-"`
	Endpoint  string `json:"-"`
	Bucket    string `json:"-"`
	Region    string
	AccessKey string `json:"-"`
	SecretKey string `json:"-"`
}

func (Options) String() string     { return "blob.Options{redacted}" }
func (o Options) GoString() string { return o.String() }

var (
	ErrOptions = errors.New("文件存储配置无效")
	ErrRemote  = errors.New("对象存储请求失败")
	bucketName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	regionName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	cosBucket  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]+-[0-9]+$`)
)

func (o Options) normalized() (Options, error) {
	if o.Driver == "" {
		o.Driver = "local"
	}
	if o.Driver == "local" {
		if o.Dir == "" || o.Endpoint != "" || o.AccessKey != "" || o.SecretKey != "" || o.Bucket != "" || o.Region != "" {
			return Options{}, ErrOptions
		}
		return o, nil
	}
	if !bucketName.MatchString(o.Bucket) || strings.Contains(o.Bucket, "..") || !regionName.MatchString(o.Region) ||
		o.AccessKey == "" || o.SecretKey == "" || strings.ContainsAny(o.AccessKey+o.SecretKey, "\n\r\x00") {
		return Options{}, ErrOptions
	}
	switch o.Driver {
	case "oss":
		if o.Endpoint == "" {
			o.Endpoint = "https://oss-" + o.Region + ".aliyuncs.com"
		}
	case "cos":
		if !cosBucket.MatchString(o.Bucket) {
			return Options{}, ErrOptions
		}
		if o.Endpoint == "" {
			o.Endpoint = "https://" + o.Bucket + ".cos." + o.Region + ".myqcloud.com"
		}
	case "s3":
		if o.Endpoint == "" {
			o.Endpoint = "https://s3." + o.Region + ".amazonaws.com"
		}
	default:
		return Options{}, ErrOptions
	}
	u, err := url.Parse(o.Endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawPath != "" || u.Path != "" && u.Path != "/" ||
		strings.ContainsAny(o.Endpoint, "?#\\") || strings.HasSuffix(u.Host, ":") {
		return Options{}, ErrOptions
	}
	if o.Driver == "cos" && !strings.HasPrefix(u.Hostname(), o.Bucket+".") {
		return Options{}, ErrOptions
	}
	o.Endpoint = "https://" + u.Host
	return o, nil
}

func (o Options) Validate() error { _, err := o.normalized(); return err }

func (o Options) Open() (Store, error) {
	cfg, err := o.normalized()
	if err != nil {
		return nil, err
	}
	var store Store
	switch cfg.Driver {
	case "local":
		store, err = NewLocal(cfg.Dir)
	case "s3":
		store, err = newS3(cfg)
	case "oss":
		store, err = newOSS(cfg, nil)
	case "cos":
		store, err = newCOS(cfg, nil)
	default:
		return nil, ErrOptions
	}
	if err != nil {
		return nil, err
	}
	return store, nil
}

func objectHTTP(transport http.RoundTripper) *http.Client {
	return &http.Client{Transport: transport, Timeout: 20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return ErrRemote }}
}

// 上游错误可能包含签名请求头、对象名及账号，边界只公开稳定错误和上下文取消。
func objectError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, ErrInvalid) {
		return ErrInvalid
	}
	return ErrRemote
}
