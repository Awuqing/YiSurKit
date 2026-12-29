package blob

import (
	"bytes"
	"context"
	"errors"
	"hash/crc64"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestProviderRequests(t *testing.T) {
	for _, kind := range []string{"oss", "cos"} {
		t.Run(kind, func(t *testing.T) {
			cfg := Options{Driver: kind, Bucket: "sample-1234567890", Region: "cn-hangzhou", AccessKey: "example-id", SecretKey: "synthetic-value"}
			host := cfg.Bucket + ".oss-cn-hangzhou.aliyuncs.com"
			if kind == "cos" {
				cfg.Region = "ap-shanghai"
				host = cfg.Bucket + ".cos.ap-shanghai.myqcloud.com"
			}
			cfg, err := cfg.normalized()
			if err != nil {
				t.Fatal(err)
			}
			var store Store
			var data []byte
			calls := 0
			var fail bool
			intercept := transport(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Host != host || r.URL.Scheme != "https" || r.URL.Path != "/files/"+testKey || r.Header.Get("Authorization") == "" {
					t.Error("SDK 未使用私有桶地址和签名")
				}
				if fail {
					return nil, errors.New("synthetic-value")
				}
				resp := &http.Response{Request: r, Status: "200 OK", StatusCode: 200, Header: http.Header{}, Body: http.NoBody}
				switch r.Method {
				case http.MethodPut:
					if r.Header.Get("x-"+kind+"-forbid-overwrite") != "true" {
						t.Error("缺少禁止覆盖请求头")
					}
					var e error
					data, e = io.ReadAll(r.Body)
					if e != nil {
						t.Error(e)
					}
					_ = r.Body.Close()
					if kind == "cos" {
						resp.Header.Set("x-cos-hash-crc64ecma", strconv.FormatUint(crc64.Checksum(data, crc64.MakeTable(crc64.ECMA)), 10))
					}
				case http.MethodGet:
					resp.Body = io.NopCloser(bytes.NewReader(data))
					resp.ContentLength = int64(len(data))
				case http.MethodDelete:
					resp.StatusCode = 204
					resp.Status = "204 No Content"
					data = nil
				default:
					t.Errorf("意外的存储操作 %s", r.Method)
				}
				return resp, nil
			})
			if kind == "cos" {
				store, err = newCOS(cfg, intercept)
			} else {
				store, err = newOSS(cfg, intercept)
			}
			if err != nil {
				t.Fatal(err)
			}
			verifyStore(t, store)
			if calls != 3 || data != nil {
				t.Fatal("写入、读取、删除请求不完整")
			}
			cancelled, cancel := context.WithCancel(context.Background())
			cancel()
			if err = store.Put(cancelled, testKey, []byte("document")); !errors.Is(err, context.Canceled) || calls != 3 {
				t.Fatal("已取消的操作仍访问服务")
			}
			fail = true
			if _, err = store.Get(context.Background(), testKey); !errors.Is(err, ErrRemote) || strings.Contains(err.Error(), cfg.SecretKey) {
				t.Fatal("上游失败时未脱敏")
			}
		})
	}
}

func TestObjectConfiguration(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(dir, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if store, err := (Options{Dir: dir}).Open(); store != nil || err == nil {
		t.Fatal("打开失败时返回了不可用的文件存储")
	}
	base := Options{Driver: "s3", Bucket: "private-files", Region: "us-east-1", AccessKey: "example", SecretKey: "synthetic"}
	for _, endpoint := range []string{"http://example.test", "https://test@example.test", "https://example.test?q=1", "https://example.test#x", "https://example.test/path"} {
		cfg := base
		cfg.Endpoint = endpoint
		if _, err := cfg.Open(); !errors.Is(err, ErrOptions) {
			t.Fatal("接受了无效 endpoint")
		}
	}
	if _, err := NewCOS("https://other.cos.ap-shanghai.myqcloud.com", "bucket-1234567890", "ap-shanghai", "id", "key"); err != ErrOptions {
		t.Fatal("接受了不匹配的 COS 桶名")
	}
	if _, err := NewOSS("", "bucket", "cn-hangzhou", "id", "key"); err != nil {
		t.Fatal(err)
	}
	if _, err := NewCOS("", "bucket-1234567890", "ap-shanghai", "id", "key"); err != nil {
		t.Fatal(err)
	}
	if _, err := base.Open(); err != nil {
		t.Fatal(err)
	}
	if _, err := read(io.NopCloser(bytes.NewReader(make([]byte, MaxBytes+1)))); !errors.Is(err, ErrInvalid) {
		t.Fatal("超长响应未拒绝")
	}
}

func TestNoProviderRedirect(t *testing.T) {
	hits := 0
	httpClient := objectHTTP(transport(func(r *http.Request) (*http.Response, error) {
		hits++
		if hits != 1 {
			t.Fatal("存储请求被重定向")
		}
		return &http.Response{StatusCode: 307, Header: http.Header{"Location": {"https://other.example.invalid"}}, Body: http.NoBody, Request: r}, nil
	}))
	if _, err := httpClient.Get("https://bucket.example.invalid/test"); !errors.Is(err, ErrRemote) || hits != 1 {
		t.Fatal("未关闭跨站跳转", err)
	}
}

func TestLocalPublishesOnce(t *testing.T) {
	dir := t.TempDir()
	store, err := NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err = store.Put(ctx, testKey, []byte("first")); err != nil {
		t.Fatal(err)
	}
	if err = store.Put(ctx, testKey, []byte("second")); !errors.Is(err, os.ErrExist) {
		t.Fatal("覆盖已有文件")
	}
	data, err := store.Get(ctx, testKey)
	if err != nil || string(data) != "first" {
		t.Fatal("原文件发生改变")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 || files[0].Name() != filepath.Base(testKey) {
		t.Fatal("临时文件未清理")
	}
}
