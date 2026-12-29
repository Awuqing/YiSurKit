package platform

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/federation"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
	"github.com/pquerna/otp/totp"
)

type federationBrowser struct {
	t                   *testing.T
	app                 *Server
	cookies             map[string]*http.Cookie
	csrf, authorization string
	remoteAddr          string
}

func (f *federationBrowser) send(method, path string, in any, status int, out any) *http.Response {
	f.t.Helper()
	var body, media string
	if v, ok := in.(url.Values); ok {
		body, media = v.Encode(), "application/x-www-form-urlencoded"
	} else if in != nil {
		body, media = encoded(in), "application/json"
	}
	req := httptest.NewRequest(method, "http://127.0.0.1"+path, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:8912"
	if f.remoteAddr != "" {
		req.RemoteAddr = f.remoteAddr
	}
	req.Header.Set("User-Agent", "Chrome/150.0")
	if media != "" {
		req.Header.Set("Content-Type", media)
	}
	if f.authorization != "" {
		req.Header.Set("Authorization", f.authorization)
	}
	if f.csrf != "" {
		req.Header.Set("X-CSRF-Token", f.csrf)
	}
	for _, cookie := range f.cookies {
		if strings.HasPrefix(req.URL.Path, cookie.Path) {
			req.AddCookie(cookie)
		}
	}
	w := httptest.NewRecorder()
	f.app.ServeHTTP(w, req)
	res := w.Result()
	defer res.Body.Close()
	if res.StatusCode != status {
		var problem p.Problem
		_ = json.Unmarshal(w.Body.Bytes(), &problem)
		f.t.Fatalf("%s %s want %d got %d %s", method, req.URL.Path, status, res.StatusCode, problem.Code)
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			f.t.Fatal(err)
		}
	}
	for _, cookie := range res.Cookies() {
		if f.cookies == nil {
			f.cookies = map[string]*http.Cookie{}
		}
		if cookie.MaxAge < 0 {
			delete(f.cookies, cookie.Name)
		} else {
			f.cookies[cookie.Name] = cookie
		}
	}
	return res
}

func (f *federationBrowser) sms(phone string, otp string, status int) p.Session {
	f.t.Helper()
	var code p.Challenge
	f.send("POST", "/v1/auth/sms", p.ChallengeRequest{Phone: phone}, 200, &code)
	var v p.Session
	f.send("POST", "/v1/auth/sessions", p.LoginRequest{ChallengeID: code.ChallengeID, Phone: phone, Code: code.LocalCode, OTP: otp}, status, &v)
	f.csrf = v.CSRFToken
	return v
}

func TestAdministratorIP(t *testing.T) {
	now := time.Now()
	cfg := newConfig(t)
	cfg.Modules = []string{"federation"}
	cfg.Clock = func() time.Time { return now }
	app := must(Open(ctx, cfg))
	defer app.Close()
	admin := &federationBrowser{app: app, t: t}
	admin.sms(owner, "", 200)
	var policy p.LoginPolicy
	admin.send("GET", "/v1/security/login", nil, 200, &policy)
	policy.AdminAllow = "127.0.0.0/8"
	policy.AdminDeny = "127.0.0.2"
	admin.send("PUT", "/v1/security/login", policy, 200, nil)
	partner := &federationBrowser{app: app, t: t, remoteAddr: "127.0.0.2:8912"}
	partner.sms("13912345920", "", 200)
	partner.send("GET", "/v1/session", nil, 200, nil)
	admin.remoteAddr = partner.remoteAddr
	admin.send("GET", "/v1/session", nil, 403, nil)
	now = now.Add(61 * time.Second)
	blocked := &federationBrowser{app: app, t: t, remoteAddr: partner.remoteAddr}
	blocked.sms(owner, "", 403)
	blocked.send("GET", "/v1/session", nil, 401, nil)
	admin.remoteAddr = "127.0.0.1:8912"
	admin.send("GET", "/v1/session", nil, 200, nil)
}

type simulatedProvider struct{}

func (simulatedProvider) RoundTrip(req *http.Request) (*http.Response, error) {
	payload := `{"id":4321}`
	switch req.URL.Host + req.URL.Path {
	case "github.com/login/oauth/access_token":
		payload = `{"access_token":"mock"}`
	case "api.github.com/user":
	default:
		return nil, federation.ErrProvider
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(payload))}, nil
}

func (f *federationBrowser) github(binding bool) string {
	f.t.Helper()
	path := "/v1/auth/providers/github"
	if binding {
		path = "/v1/session/providers/github"
	}
	var redirect p.OAuthRedirect
	f.send("POST", path, p.Empty{}, 200, &redirect)
	link, err := url.Parse(redirect.URL)
	if err != nil || link.Host != "github.com" || link.Query().Get("code_challenge") == "" {
		f.t.Fatal("无效的第三方地址")
	}
	callback := "/v1/auth/providers/github/callback?code=ok&state=" + url.QueryEscape(link.Query().Get("state"))
	outsider := &federationBrowser{t: f.t, app: f.app}
	if got := outsider.send("GET", callback, nil, 303, nil).Header.Get("Location"); got != "/?oauth=failed" {
		f.t.Fatal("回调未绑定原始浏览器")
	}
	result := f.send("GET", callback, nil, 303, nil).Header.Get("Location")
	if got := f.send("GET", callback, nil, 303, nil).Header.Get("Location"); got != "/?oauth=failed" {
		f.t.Fatal("重复回调")
	}
	return result
}

// 外部环境变量只允许指向隔离空库。第三方请求始终经内存传输，不连接真实渠道。
func TestFederationDatabase(t *testing.T) {
	now := time.Date(2032, 2, 10, 11, 10, 5, 0, time.UTC)
	t.Setenv("YISURKIT_OAUTH_GITHUB_ID", "sample-client")
	t.Setenv("YISURKIT_OAUTH_GITHUB_SECRET", "sample-secret")
	cfg := newConfig(t)
	cfg.Modules = []string{"federation", "messages"}
	cfg.Origin = "https://kit.example"
	cfg.Clock = func() time.Time { return now }
	if driver, dsn := os.Getenv("YISURKIT_FEDERATION_TEST_DRIVER"), os.Getenv("YISURKIT_FEDERATION_TEST_DSN"); driver != "" || dsn != "" {
		if driver != "mysql" && driver != "postgres" || dsn == "" {
			t.Fatal("请同时提供专用空库方言及连接配置")
		}
		cfg.Database = ""
		cfg.RequireEmptyDatabase = true
		cfg.DatabaseOptions = storage.Options{Driver: storage.Dialect(driver), DSN: dsn}
	}
	app, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.federation().transport = simulatedProvider{}
	admin := &federationBrowser{t: t, app: app}
	first := admin.sms(owner, "", 200)
	if !first.Owner {
		t.Fatal("初始管理员登录失败")
	}
	admin.send("POST", "/v1/session/renew", p.Empty{}, 200, nil)
	testFederationJWT(t, admin)
	testFederationAuthorization(t, admin)
	var policy p.LoginPolicy
	admin.send("GET", "/v1/security/login", nil, 200, &policy)
	policy.AdminDeny = "127.0.0.0/8"
	admin.send("PUT", "/v1/security/login", policy, 400, nil)
	policy.AdminDeny = "192.0.2.0/24"
	policy.AdminAllow = "127.0.0.0/8"
	policy.Deny = "127.0.0.0/8"
	admin.send("PUT", "/v1/security/login", policy, 400, nil)
	policy.Deny = "192.0.2.0/24"
	policy.Allow = "127.0.0.1"
	policy.PasswordHistory = 2
	admin.send("PUT", "/v1/security/login", policy, 200, &policy)
	creds := p.AccountCredentials{Account: "test_admin", Password: "initial-password-2040"}
	admin.send("PUT", "/v1/session/account", creds, 200, nil)
	admin.send("PUT", "/v1/session/account", creds, 400, nil)
	other := &federationBrowser{t: t, app: app}
	if other.github(false) != "/?oauth=unbound" {
		t.Fatal("第三方账号不得自动注册")
	}
	if admin.github(true) != "/?oauth=linked" {
		t.Fatal("绑定失败")
	}
	if other.github(false) != "/?oauth=ok" {
		t.Fatal("已绑定账号无法登录")
	}
	var logged p.Session
	other.send("GET", "/v1/session", nil, 200, &logged)
	if logged.User.ID != first.User.ID || logged.AuthMethod != "oauth:github" {
		t.Fatal("第三方用户匹配失败")
	}
	other.csrf = logged.CSRFToken
	other.send("DELETE", "/v1/session/providers/github", nil, 403, nil)
	var channels p.OAuthChannels
	admin.send("GET", "/v1/session/providers", nil, 200, &channels)
	if len(channels.Items) == 0 || !channels.Items[0].Bound {
		t.Fatal("未呈现绑定状态")
	}
	var devices p.SessionDevices
	admin.send("GET", "/v1/security/sessions", nil, 200, &devices)
	if devices.Total != 2 || devices.Items[0].IP != "127.0.0.1" || devices.Items[0].Client != "Chrome" {
		t.Fatal("会话设备信息不正确")
	}
	admin.send("DELETE", "/v1/security/sessions/"+devices.Items[0].ID, nil, 200, nil)
	other.send("GET", "/v1/session", nil, 401, nil)
	var setup p.FactorSetup
	admin.send("POST", "/v1/session/factor/setup", p.Empty{}, 200, &setup)
	otp := func() string { return must(totp.GenerateCode(setup.Secret, now)) }
	admin.send("POST", "/v1/session/factor", p.OAuthFactor{OTP: otp()}, 200, nil)
	creds.OTP = otp()
	other.send("POST", "/v1/auth/accounts", creds, 403, nil)
	if other.github(false) != "/?oauth=factor" {
		t.Fatal("第三方登录未要求二次验证")
	}
	other.send("GET", "/v1/session", nil, 401, nil)
	now = now.Add(31 * time.Second)
	other.send("POST", "/v1/auth/confirm", p.OAuthFactor{OTP: otp()}, 200, &logged)
	if logged.User.ID != first.User.ID || len(logged.Menus) == 0 {
		t.Fatal("验证后未返回完整登录会话")
	}
	admin.send("DELETE", "/v1/session/providers/github", nil, 200, nil)
	other.send("GET", "/v1/session", nil, 401, nil)
	now = now.Add(31 * time.Second)
	creds.OTP = otp()
	other.send("POST", "/v1/auth/accounts", creds, 200, &logged)
	if logged.AuthMethod != "account" {
		t.Fatal("账号登录失败")
	}
	other.csrf = logged.CSRFToken
	other.send("POST", "/v1/session/verification", p.OAuthFactor{Method: "totp", OTP: otp()}, 403, nil)
	now = now.Add(31 * time.Second)
	other.send("POST", "/v1/session/verification", p.OAuthFactor{Method: "totp", OTP: otp()}, 200, nil)
	other.send("GET", "/v1/session/providers", nil, 200, &channels)
	if !channels.RecentCode {
		t.Fatal("验证器会话复核没有生效")
	}
	policy.Sessions = 1
	policy.IdleMinutes = 2
	admin.send("PUT", "/v1/security/login", policy, 200, nil)
	admin.send("GET", "/v1/session", nil, 401, nil)
	now = now.Add(121 * time.Second)
	other.send("GET", "/v1/session", nil, 401, nil)
	recovered := other.sms(owner, setup.Recovery, 200)
	if !recovered.Owner {
		t.Fatal("恢复码无法使用")
	}
	other.send("GET", "/v1/session/providers", nil, 200, &channels)
	if channels.MFA {
		t.Fatal("恢复后原验证器未失效")
	}
	other.send("GET", "/v1/security/login", nil, 200, &policy)
	policy.Sessions, policy.IdleMinutes, policy.PasswordKinds = 10, 0, 4
	other.send("PUT", "/v1/security/login", policy, 200, nil)
	other.send("DELETE", "/v1/session/devices", nil, 200, nil)
	other.send("GET", "/v1/session", nil, 401, nil)
	testFederationEnrollment(t, app, &now)
}

func testFederationJWT(t *testing.T, f *federationBrowser) {
	t.Helper()
	var pair, rotated p.AccessPair
	f.send("POST", "/v1/auth/token", p.Empty{}, 200, &pair)
	api := &federationBrowser{t: t, app: f.app, authorization: "Bearer " + pair.AccessToken}
	var v p.Session
	api.send("GET", "/v1/session", nil, 200, &v)
	if v.CSRFToken != "" || !v.Owner {
		t.Fatal("令牌会话不应暴露浏览器 CSRF")
	}
	api.send("POST", "/v1/auth/token", p.Empty{}, 403, nil)
	mixed := *f
	mixed.authorization = api.authorization
	mixed.send("GET", "/v1/session", nil, 401, nil)
	f.send("POST", "/v1/auth/refresh", p.AccessRefresh{RefreshToken: pair.RefreshToken}, 200, &rotated)
	if rotated.RefreshToken == pair.RefreshToken || rotated.AccessToken == pair.AccessToken {
		t.Fatal("刷新未轮换")
	}
	api.send("GET", "/v1/session", nil, 401, nil)
	api.authorization = "Bearer " + rotated.AccessToken
	api.send("GET", "/v1/session", nil, 200, nil)
	f.send("POST", "/v1/auth/refresh", p.AccessRefresh{RefreshToken: pair.RefreshToken}, 401, nil)
	api.send("GET", "/v1/session", nil, 401, nil)
	f.send("POST", "/v1/auth/token", p.Empty{}, 200, &pair)
	api.authorization = "Bearer " + pair.AccessToken
	f.send("DELETE", "/v1/session/tokens", nil, 200, nil)
	api.send("GET", "/v1/session", nil, 401, nil)
}

func testFederationAuthorization(t *testing.T, f *federationBrowser) {
	t.Helper()
	const callback = "https://app.example/callback?from=site"
	var client p.OAuthAppSecret
	input := p.OAuthAppChange{Name: "报表应用", RedirectURI: callback, Scope: "profile", Enabled: true}
	f.send("POST", "/v1/security/apps", input, 200, &client)
	verifier := strings.Repeat("z", 43)
	q := url.Values{"response_type": {"code"}, "scope": {"profile"}, "client_id": {client.ID}, "state": {"independent-state"}, "redirect_uri": {callback}, "code_challenge": {federation.Challenge(verifier)}, "code_challenge_method": {"S256"}}
	auth := func(status int) *http.Response {
		return f.send("GET", "/v1/oauth/authorize?"+q.Encode(), nil, status, nil)
	}
	q.Set("redirect_uri", callback+"x")
	auth(400)
	q.Set("redirect_uri", callback)
	q.Set("scope", "profile email")
	auth(400)
	q.Set("scope", "profile")
	decision := func(allow bool) url.Values {
		location := must(url.Parse(auth(303).Header.Get("Location")))
		id := location.Query().Get("sso")
		var prompt p.AuthorizationPrompt
		f.send("GET", "/v1/session/consent?request="+id, nil, 200, &prompt)
		if prompt.Name != input.Name || prompt.Scope != "profile" {
			t.Fatal("授权信息错误")
		}
		var redirect p.OAuthRedirect
		f.send("POST", "/v1/session/consent", p.AuthorizationDecision{Request: id, Allow: allow}, 200, &redirect)
		target := must(url.Parse(redirect.URL))
		args := target.Query()
		if target.Host != "app.example" || args.Get("from") != "site" || args.Get("state") != q.Get("state") {
			t.Fatal("授权目标或状态不一致")
		}
		return args
	}
	if res := decision(false); res.Get("error") != "access_denied" || res.Has("code") {
		t.Fatal("拒绝授权后不应签发授权码")
	}
	code := decision(true).Get("code")
	external := &federationBrowser{t: t, app: f.app}
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {client.ID}, "client_secret": {client.Secret}, "redirect_uri": {callback}, "code": {code}, "code_verifier": {strings.Repeat("x", 43)}}
	external.send("POST", "/v1/oauth/token", form, 400, nil)
	form.Set("code_verifier", verifier)
	var result struct {
		Access string `json:"access_token"`
	}
	external.send("POST", "/v1/oauth/token", form, 200, &result)
	external.send("POST", "/v1/oauth/token", form, 400, nil)
	external.authorization = "Bearer " + result.Access
	var me map[string]any
	external.send("GET", "/v1/oauth/userinfo", nil, 200, &me)
	if me["sub"] == nil || me["name"] == nil || len(me) != 2 {
		t.Fatal("外部应用身份范围错误")
	}
	external.send("GET", "/v1/session", nil, 401, nil)
	old := external.authorization
	external.authorization = ""
	external.send("POST", "/v1/oauth/revoke", url.Values{"client_id": {client.ID}, "client_secret": {client.Secret}, "token": {result.Access}}, 200, nil)
	external.authorization = old
	external.send("GET", "/v1/oauth/userinfo", nil, 401, nil)
	external.authorization = ""
	form.Set("code", decision(true).Get("code"))
	var fresh p.OAuthAppSecret
	f.send("POST", "/v1/security/apps/"+client.ID+"/rotate", p.Revision{Revision: 1}, 200, &fresh)
	external.send("POST", "/v1/oauth/token", form, 401, nil)
	form.Set("client_secret", fresh.Secret)
	external.send("POST", "/v1/oauth/token", form, 400, nil)
	input.Revision = 2
	input.Enabled = false
	f.send("PUT", "/v1/security/apps/"+client.ID, input, 200, nil)
	auth(400)
}
