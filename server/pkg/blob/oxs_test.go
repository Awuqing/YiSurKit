package blob

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

// 只拦截实际 SDK 生成的请求，断言方法、桶、签名和防覆盖头，不连接任何云服务。
func TestOxsProviders(t *testing.T) {
	for _, tc := range []struct{ driver, region, endpoint, host string }{
		{"minio", "", "https://store.example.test:9000", "store.example.test:9000"},
		{"qiniu", "cn-east-1", "", "s3.cn-east-1.qiniucs.com"},
		{"r2", "", "https://account.r2.cloudflarestorage.com", "account.r2.cloudflarestorage.com"},
		{"obs", "cn-north-4", "", "bucket.obs.cn-north-4.myhuaweicloud.com"},
	} {
		t.Run(tc.driver, func(t *testing.T) {
			opt := Options{Driver: tc.driver, Endpoint: tc.endpoint, Region: tc.region, Bucket: "bucket", AccessKey: "example", SecretKey: "synthetic"}
			s, err := OpenObject(opt)
			if err != nil {
				t.Fatal(err)
			}
			var value []byte
			fail := false
			calls := 0
			rt := transport(func(r *http.Request) (*http.Response, error) {
				calls++
				path := "/bucket/files/" + testKey
				if tc.driver == "obs" {
					path = "/files/" + testKey
				}
				if r.URL.Host != tc.host || r.URL.Path != path || r.URL.Scheme != "https" || r.Header.Get("Authorization") == "" {
					t.Fatal("地址或签名错误")
				}
				if tc.driver == "obs" {
					headers := ""
					if r.Method == "PUT" {
						if r.Header.Get("x-obs-forbid-overwrite") != "true" {
							t.Fatal("未禁止覆盖")
						}
						headers = "x-obs-forbid-overwrite:true\n"
					}
					mac := hmac.New(sha1.New, []byte(opt.SecretKey))
					io.WriteString(mac, strings.Join([]string{r.Method, "", r.Header.Get("Content-Type"), r.Header.Get("Date"), headers + "/bucket" + path}, "\n"))
					if r.Header.Get("Authorization") != "OBS example:"+base64.StdEncoding.EncodeToString(mac.Sum(nil)) {
						t.Error("签名未覆盖请求方法或资源")
					}
				} else if r.Method == "PUT" && r.Header.Get("If-None-Match") != "*" {
					t.Error("缺少条件写入")
				}
				if fail {
					return nil, errors.New("synthetic")
				}
				resp := &http.Response{StatusCode: 200, Header: http.Header{}, Body: http.NoBody, Request: r}
				switch r.Method {
				case "PUT":
					value, err = io.ReadAll(r.Body)
				case "GET":
					resp.Body = io.NopCloser(bytes.NewReader(value))
				case "DELETE":
					resp.StatusCode = 204
					value = nil
				default:
					t.Fatal("请求方法错误")
				}
				return resp, err
			})
			switch store := s.(type) {
			case *S3:
				store.client.Config.HTTPClient = objectHTTP(rt)
			case *obsStore:
				store.client = objectHTTP(rt)
			default:
				t.Fatal("意外的驱动")
			}
			verifyStore(t, s)
			if calls != 3 || value != nil {
				t.Fatal("未完整执行读写")
			}
			fail = true
			if _, err = s.Get(context.Background(), testKey); !errors.Is(err, ErrRemote) || strings.Contains(err.Error(), opt.SecretKey) {
				t.Fatal("服务异常未脱敏")
			}
			opt.Endpoint = "https://user@example.test/unsafe"
			if _, err := OpenObject(opt); err == nil {
				t.Fatal("接受了无效的存储地址")
			}
		})
	}
}
