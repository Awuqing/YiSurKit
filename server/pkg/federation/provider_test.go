package federation

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

type localExchange func(*http.Request) (*http.Response, error)

func (f localExchange) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestProviderExchange(t *testing.T) {
	callback := "https://account.example/cb"
	verifier := strings.Repeat("a", 43)
	for _, spec := range []struct{ provider, start, exchange, profile, token, user, want string }{
		{"github", "github.com/login/oauth/authorize", "github.com/login/oauth/access_token", "api.github.com/user", `{"access_token":"sample"}`, `{"id":12}`, "12"},
		{"feishu", "accounts.feishu.cn/open-apis/authen/v1/authorize", "open.feishu.cn/open-apis/authen/v2/oauth/token", "open.feishu.cn/open-apis/authen/v1/user_info", `{"code":0,"access_token":"sample"}`, `{"code":0,"data":{"open_id":"ou_a"}}`, "ou_a"},
		{"dingtalk", "login.dingtalk.com/oauth2/auth", "api.dingtalk.com/v1.0/oauth2/userAccessToken", "api.dingtalk.com/v1.0/contact/users/me", `{"accessToken":"sample"}`, `{"unionId":"ding-a"}`, "ding-a"},
		{"wecom", "login.work.weixin.qq.com/wwlogin/sso/login", "qyapi.weixin.qq.com/cgi-bin/gettoken", "qyapi.weixin.qq.com/cgi-bin/auth/getuserinfo", `{"errcode":0,"access_token":"sample"}`, `{"errcode":0,"userid":"corp-a"}`, "corp-a"},
	} {
		t.Run(spec.provider, func(t *testing.T) {
			provider := Provider{Name: spec.provider, ClientID: "client", Secret: "client-secret", AgentID: "17"}
			endpoint, err := provider.AuthorizationURL(callback, "proof", verifier)
			if err != nil {
				t.Fatal(err)
			}
			u, err := url.Parse(endpoint)
			if err != nil || u.Scheme != "https" || u.Host+u.Path != spec.start || strings.Contains(endpoint, provider.Secret) || u.Query().Get("redirect_uri") != callback || u.Query().Get("state") != "proof" {
				t.Fatal("授权端点错误")
			}
			if (spec.provider == "github" || spec.provider == "feishu") && (u.Query().Get("code_challenge_method") != "S256" || u.Query().Get("code_challenge") != Challenge(verifier)) {
				t.Fatal("缺少 PKCE")
			}
			n := 0
			transport := localExchange(func(req *http.Request) (*http.Response, error) {
				n++
				if req.URL.Scheme != "https" {
					t.Fatal("第三方请求未使用 HTTPS")
				}
				body := spec.token
				if n == 1 {
					if req.URL.Host+req.URL.Path != spec.exchange {
						t.Fatal("换码地址错误")
					}
					switch spec.provider {
					case "wecom":
						if req.Method != "GET" || req.URL.Query().Get("corpid") != "client" || req.URL.Query().Get("corpsecret") != provider.Secret {
							t.Fatal("企业令牌请求错误")
						}
					case "github":
						if req.Method != "POST" || req.FormValue("code") != "ok" || req.FormValue("code_verifier") != verifier {
							t.Fatal("表单换码错误")
						}
					default:
						var data map[string]string
						if req.Method != "POST" || json.NewDecoder(req.Body).Decode(&data) != nil || data["code"] != "ok" {
							t.Fatal("JSON 换码错误")
						}
						if spec.provider == "feishu" && data["code_verifier"] != verifier {
							t.Fatal("缺少 verifier")
						}
					}
				} else {
					if req.Method != "GET" || req.URL.Host+req.URL.Path != spec.profile {
						t.Fatal("登录身份端点错误")
					}
					switch spec.provider {
					case "wecom":
						if req.URL.Query().Get("code") != "ok" || req.URL.Query().Get("access_token") != "sample" {
							t.Fatal("企业成员查询错误")
						}
					case "dingtalk":
						if req.Header.Get("x-acs-dingtalk-access-token") != "sample" {
							t.Fatal("个人凭据错误")
						}
					default:
						if req.Header.Get("Authorization") != "Bearer sample" {
							t.Fatal("用户身份凭据错误")
						}
					}
					body = spec.user
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			if uid, err := provider.Exchange(context.Background(), transport, "ok", callback, verifier); err != nil || uid != spec.want || n != 2 {
				t.Fatal("未返回预期的渠道用户标识", err)
			}
			for _, status := range []int{200, 302, 500} {
				calls := 0
				denied := localExchange(func(r *http.Request) (*http.Response, error) {
					calls++
					return &http.Response{StatusCode: status, Header: http.Header{"Location": {"https://invalid.example/"}}, Body: io.NopCloser(strings.NewReader(`{"error":"rejected"}`))}, nil
				})
				if uid, err := provider.Exchange(context.Background(), denied, "bad", callback, verifier); err == nil || uid != "" || calls != 1 {
					t.Fatal("不应重定向或接受错误身份")
				}
			}
		})
	}
}

func TestCredentialScopeAndExpiry(t *testing.T) {
	secret := []byte(strings.Repeat("a", 32))
	keys, err := NewKeys(secret, "site-a")
	if err != nil {
		t.Fatal(err)
	}
	other, err := NewKeys(secret, "site-b")
	if err != nil {
		t.Fatal(err)
	}
	token, err := keys.Sign("uid", "sid", "jti", 100, 200)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := keys.Verify(token, 110); err != nil || v.Subject != "uid" || v.Session != "sid" || v.ID != "jti" {
		t.Fatal("JWT 身份错误")
	}
	for _, tc := range []struct {
		k   *Keys
		now int64
	}{{other, 110}, {keys, 99}, {keys, 200}} {
		if _, err := tc.k.Verify(token, tc.now); err == nil {
			t.Fatal("不应接受跨站或失效 JWT")
		}
	}
	sealed, err := keys.Seal("uid", "sample")
	if err != nil || strings.Contains(sealed, "sample") {
		t.Fatal("种子保护失败")
	}
	if _, err := keys.Open("other", sealed); err == nil {
		t.Fatal("种子必须绑定用户")
	}
	if opened, err := keys.Open("uid", sealed); err != nil || opened != "sample" {
		t.Fatal("种子无法恢复")
	}
}
