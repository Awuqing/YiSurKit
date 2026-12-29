package blob

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

type transport func(*http.Request) (*http.Response, error)

func (fn transport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

const testKey = "file_01234567890"

func verifyStore(t *testing.T, s Store) {
	t.Helper()
	ctx := context.Background()
	if err := s.Put(ctx, "../not-a-file", nil); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if err := s.Put(ctx, testKey, make([]byte, MaxBytes+1)); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if err := s.Put(ctx, testKey, []byte("document")); err != nil {
		t.Fatal(err)
	}
	b, err := s.Get(ctx, testKey)
	if err != nil || string(b) != "document" {
		t.Fatalf("读取失败 %v", err)
	}
	if err = s.Delete(ctx, testKey); err != nil {
		t.Fatal(err)
	}
}
func TestPrivateFiles(t *testing.T) {
	dir := t.TempDir()
	s, err := NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	verifyStore(t, s)
	if err = os.Symlink(dir, filepath.Join(dir, testKey)); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Get(context.Background(), testKey); !errors.Is(err, ErrInvalid) {
		t.Fatal("拒绝链接")
	}
}
func TestS3Adapter(t *testing.T) {
	if _, err := NewS3("http://example.test", "bucket", "region", "test", "test"); err == nil {
		t.Fatal("需 HTTPS")
	}
	s, err := NewS3("https://example.test", "bucket", "region", "test", "test")
	if err != nil {
		t.Fatal(err)
	}
	var saved []byte
	calls := 0
	s.client.Config.HTTPClient = &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "example.test" || r.URL.Path != "/bucket/files/"+testKey || r.Header.Get("Authorization") == "" {
			t.Error("请求目标或签名配置不正确")
		}
		out := &http.Response{StatusCode: 200, Header: http.Header{}, Body: http.NoBody}
		switch r.Method {
		case "PUT":
			if r.Header.Get("If-None-Match") != "*" {
				t.Error("缺少 S3 条件写入请求头")
			}
			saved, err = io.ReadAll(r.Body)
			if err != nil {
				return nil, err
			}
		case "GET":
			out.Body = io.NopCloser(bytes.NewReader(saved))
		case "DELETE":
			saved = nil
			out.StatusCode = 204
		default:
			t.Error("意外请求")
		}
		return out, nil
	})}
	verifyStore(t, s)
	if saved != nil || calls != 3 {
		t.Fatal("未完成 S3 写入、读取、删除")
	}
}
