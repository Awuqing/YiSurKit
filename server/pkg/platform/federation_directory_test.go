package platform

import (
	"errors"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/federation"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/sdk"
	"github.com/pquerna/otp/totp"
)

func (f *federationBrowser) oidc(fixture directoryFixture, binding bool, variant string) string {
	f.t.Helper()
	path := "/v1/auth/providers/oidc"
	if binding {
		path = "/v1/session/providers/oidc"
	}
	var out p.OAuthRedirect
	f.send("POST", path, p.Empty{}, 200, &out)
	dest := must(url.Parse(out.URL))
	q := dest.Query()
	if "https://"+dest.Host != fixture.issuer || dest.Path != "/authorize" || q.Get("scope") != "openid" || q.Get("code_challenge_method") != "S256" || len(q.Get("code_challenge")) != 43 || len(q.Get("nonce")) != 43 || q.Get("code_challenge") == q.Get("nonce") {
		f.t.Fatal("OIDC 授权参数不正确")
	}
	callback := must(url.Parse(q.Get("redirect_uri")))
	fields := url.Values{"code": {q.Get("code_challenge") + "." + q.Get("nonce") + "." + variant}, "state": {q.Get("state")}, "iss": {fixture.issuer}}
	if variant == "callback-issuer" {
		fields.Set("iss", "https://other.example")
	}
	callback.RawQuery = fields.Encode()
	outsider := &federationBrowser{t: f.t, app: f.app}
	if got := outsider.send("GET", callback.RequestURI(), nil, 303, nil).Header.Get("Location"); got != "/?oauth=failed" {
		f.t.Fatal("未校验 OIDC 发起浏览器")
	}
	result := f.send("GET", callback.RequestURI(), nil, 303, nil).Header.Get("Location")
	if got := f.send("GET", callback.RequestURI(), nil, 303, nil).Header.Get("Location"); got != "/?oauth=failed" {
		f.t.Fatal("已消费的 OIDC 回调被再次接受")
	}
	return result
}

func TestFederationDirectory(t *testing.T) {
	fixture := newDirectoryFixture(t)
	now := time.Now().UTC().Truncate(time.Second)
	cfg := newConfig(t)
	cfg.Modules = []string{"federation"}
	cfg.Origin = "https://service.example"
	cfg.Clock = func() time.Time { return now }
	if opts := systemTestOptions(t, "YISURKIT_DIRECTORY_TEST"); opts.Driver != "" {
		cfg.RequireEmptyDatabase = true
		cfg.DatabaseOptions = opts
		cfg.Database = ""
	}
	app := must(Open(ctx, cfg))
	defer app.Close()
	admin := &federationBrowser{t: t, app: app}
	subject := admin.sms(owner, "", 200)
	var channels p.OAuthChannels
	admin.send("GET", "/v1/auth/providers", nil, 200, &channels)
	enabled := map[string]bool{}
	for _, item := range channels.Items {
		enabled[item.Provider] = item.Enabled
	}
	if !enabled["oidc"] || !enabled["ldap"] {
		t.Fatal("企业渠道未呈现")
	}
	other := &federationBrowser{t: t, app: app}
	if other.oidc(fixture, false, "valid") != "/?oauth=unbound" {
		t.Fatal("未绑定身份不能建立账号")
	}
	if admin.oidc(fixture, true, "valid") != "/?oauth=linked" {
		t.Fatal("OIDC 绑定失败")
	}
	if other.oidc(fixture, false, "valid") != "/?oauth=ok" {
		t.Fatal("OIDC 登录失败")
	}
	var linked p.Session
	other.send("GET", "/v1/session", nil, 200, &linked)
	if linked.AuthMethod != "oauth:oidc" || linked.User.ID != subject.User.ID {
		t.Fatal("OIDC 用户不一致")
	}
	other.csrf = linked.CSRFToken
	creds := p.DirectoryCredentials{Account: "reader", Password: samplePassword}
	other.send("POST", "/v1/session/directory", creds, 403, nil)
	admin.send("DELETE", "/v1/session/providers/oidc", nil, 200, nil)
	other.send("GET", "/v1/session", nil, 401, nil)
	const sessions = "/v1/auth/directory/sessions"
	other.send("POST", sessions, creds, 401, nil)
	admin.send("POST", "/v1/session/directory", creds, 200, nil)
	admin.send("POST", "/v1/session/directory", creds, 409, nil)
	other.send("POST", sessions, creds, 200, &linked)
	if linked.AuthMethod != "oauth:ldap" || linked.User.ID != subject.User.ID || len(linked.Menus) == 0 {
		t.Fatal("LDAPS 登录或菜单加载失败")
	}
	other.csrf = linked.CSRFToken
	other.send("DELETE", "/v1/session/providers/ldap", nil, 403, nil)
	admin.send("DELETE", "/v1/session/providers/ldap", nil, 200, nil)
	other.send("GET", "/v1/session", nil, 401, nil)
	admin.send("POST", "/v1/session/directory", creds, 200, nil)
	var setup p.FactorSetup
	admin.send("POST", "/v1/session/factor/setup", p.Empty{}, 200, &setup)
	otp := func() p.OAuthFactor { return p.OAuthFactor{OTP: must(totp.GenerateCode(setup.Secret, now))} }
	admin.send("POST", "/v1/session/factor", otp(), 200, nil)
	now = now.Add(31 * time.Second)
	srv := httptest.NewServer(app)
	defer srv.Close()
	api := must(sdk.New(srv.URL))
	var problem *sdk.APIError
	if _, err := api.DirectoryLogin(ctx, creds); !errors.As(err, &problem) || problem.Code != "otp_required" {
		t.Fatal("目录登录应要求二次验证")
	}
	if _, err := api.Session(ctx); err == nil {
		t.Fatal("二次验证之前签发了会话")
	}
	var payload string
	if err := app.db.QueryRow("SELECT payload FROM kit_fed_pending WHERE purpose='factor'").Scan(&payload); err != nil || strings.Contains(payload, samplePassword) || strings.Contains(payload, creds.Account) {
		t.Fatal("二次验证票据不符合要求")
	}
	v := must(api.OAuthConfirm(ctx, otp()))
	if v.User.ID != subject.User.ID || v.AuthMethod != "oauth:ldap" {
		t.Fatal("目录二次验证失败")
	}
	_ = must(api.RenewSession(ctx))
	_ = must(api.Logout(ctx))
	if _, err := api.Session(ctx); err == nil {
		t.Fatal("登出后会话仍可用")
	}
}

func TestFederationEnterpriseValidation(t *testing.T) {
	fixture := newDirectoryFixture(t)
	directory := must(federation.NewDirectory(federation.DirectoryOptions{
		URL: fixture.directory, RootPEM: fixture.ca, BaseDN: sampleBase, LoginAttr: "sAMAccountName", SubjectAttr: "objectGUID",
		BindDN: sampleServiceDN, BindPassword: sampleServicePassword,
	}))
	id, err := directory.Authenticate(ctx, "reader", samplePassword)
	if err != nil || !strings.HasSuffix(id, "000102030405060708090a0b0c0d0e0f") {
		t.Fatal("目录查询、用户权限复查或二进制 ID 处理失败")
	}
	cfg := newConfig(t)
	cfg.Modules = []string{"federation"}
	cfg.Origin = "https://service.example"
	app := must(Open(ctx, cfg))
	defer app.Close()
	admin := &federationBrowser{t: t, app: app}
	admin.sms(owner, "", 200)
	for _, variant := range []string{"callback-issuer", "issuer", "audience", "expired", "nonce", "subject", "party", "missing-party", "hash"} {
		if got := admin.oidc(fixture, true, variant); got != "/?oauth=failed" {
			t.Fatalf("错误的 %s 被接受", variant)
		}
	}
	var count int
	if err := app.db.QueryRow("SELECT count(*) FROM kit_fed_links").Scan(&count); err != nil || count != 0 {
		t.Fatal("无效的 ID 令牌创建了绑定")
	}
}
