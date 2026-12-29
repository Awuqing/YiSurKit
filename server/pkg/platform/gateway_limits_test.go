package platform

import (
	"errors"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/sdk"
)

func TestCallLimits(t *testing.T) {
	opts := systemTestOptions(t, "YISURKIT_LIMITS_TEST")
	var now atomic.Int64
	now.Store((time.Now().Unix()/86400+1)*86400 - 100)
	var config Config
	f := start(t, func(cfg *Config) {
		cfg.Modules = []string{"gateway", "apikeys"}
		cfg.Clock = func() time.Time { return time.Unix(now.Load(), 0) }
		if opts.Driver != "" {
			cfg.Database = ""
			cfg.DatabaseOptions = opts
			cfg.RequireEmptyDatabase = true
		}
		config = *cfg
	})
	a := f.admin
	svc := must(a.CreateService(ctx, p.NewServiceAccount{Name: "查询服务", Role: "user", Unit: "root"}))
	key := must(a.CreateCredential(ctx, p.NewCredential{Name: "同步目录", UserID: svc.ID, Scopes: []string{"Files", "Upload"}, AllowedIP: "127.0.0.1", PerMinute: 100, PerDay: 500, ExpiresAt: now.Load() + 3600}))
	targets := must(a.CallTargets(ctx, p.CallTargetQuery{Scope: "credential", Keyword: "同步"}))
	if len(targets.Items) != 1 || targets.Items[0].ID != key.Credential.ID {
		t.Fatal(targets)
	}
	cl := must(sdk.NewBearer(f.url, key.Secret))
	_, err := a.SetCallLimit(ctx, p.CallLimitInput{Scope: "global", Operation: "Login", PerDay: 1})
	wantCode(t, err, "invalid_input")
	global := must(a.SetCallLimit(ctx, p.CallLimitInput{Scope: "global", Operation: "Files", PerDay: 4}))
	must(a.SetCallLimit(ctx, p.CallLimitInput{Scope: "user", Target: svc.ID, PerMinute: 10}))
	must(a.SetCallLimit(ctx, p.CallLimitInput{Scope: "ip", Target: "127.0.0.1", Operation: "Files", PerMinute: 9}))
	credential := must(a.SetCallLimit(ctx, p.CallLimitInput{Scope: "credential", Target: key.Credential.ID, Operation: "Files", PerMinute: 3}))
	config.RequireEmptyDatabase = false
	peer := must(Open(ctx, config))
	defer peer.Close()
	http2 := httptest.NewServer(peer)
	defer http2.Close()
	second := must(sdk.NewBearer(http2.URL, key.Secret))
	results := make(chan error, 16)
	for i := range cap(results) {
		client := cl
		if i%2 == 1 {
			client = second
		}
		go func() { _, e := client.Files(ctx, p.FileQuery{}); results <- e }()
	}
	allowed := 0
	for range cap(results) {
		if e := <-results; e != nil {
			var api *sdk.APIError
			if !errors.As(e, &api) || api.Status != 429 {
				t.Fatalf("并发额度 %v", e)
			}
		} else {
			allowed++
		}
	}
	if allowed != 3 {
		t.Fatal("多个实例未共享额度", allowed)
	}
	for _, v := range must(a.CallLimits(ctx, p.Page{})).Items {
		if v.MinuteUsed != 3 || v.DayUsed != 3 {
			t.Fatal("同时命中多条规则时，拒绝的请求不应计数", v)
		}
	}
	must(credentialUpdate(a, credential, 2))
	_, err = credentialUpdate(a, credential, 8)
	wantCode(t, err, "revision_conflict")
	_, err = cl.Files(ctx, p.FileQuery{})
	wantCode(t, err, "rate_limited")
	now.Add(60)
	must(cl.Files(ctx, p.FileQuery{}))
	_, err = second.Files(ctx, p.FileQuery{})
	wantCode(t, err, "rate_limited")
	must(cl.Upload(ctx, p.Upload{Name: "测试.txt", Data: []byte("OK")}))
	now.Add(42)
	must(second.Files(ctx, p.FileQuery{}))
	if count := must(a.Credentials(ctx, p.CredentialQuery{})).Items[0]; count.Today != 1 || count.Calls != 6 {
		t.Fatal("凭据额度应与规则在同一事务计费", count.Calls, count.Today)
	}
	peer.gateway.flush(ctx, 4096)
	usage := must(a.AccessUsage(ctx, p.UsageQuery{Scope: "credential", Target: key.Credential.ID, Days: 1}))
	if len(usage.Items) != 2 || usage.Items[0].Success != 5 || usage.Items[0].Rejected != 15 || usage.Items[0].Sent == 0 || usage.Items[1].Received == 0 {
		t.Fatal("调用统计不符", usage)
	}
	must(a.RemoveCallLimit(ctx, global.ID, p.Revision{Revision: global.Revision}))
	if list := must(a.CallLimits(ctx, p.Page{})); list.Total != 3 {
		t.Fatal(list)
	}
}
func credentialUpdate(a *sdk.Client, in p.CallLimitInput, rpm int64) (p.CallLimitInput, error) {
	in.PerMinute = rpm
	return a.SetCallLimit(ctx, in)
}

func TestApplicationLimits(t *testing.T) {
	t.Setenv("YISURKIT_SSO_TARGETS", "")
	f := start(t, func(cfg *Config) { cfg.Modules = []string{"gateway", "federation"} })
	admin := &federationBrowser{t: t, app: f.app}
	f.clock.Add(61)
	admin.sms(owner, "", 200)
	app := admin.registerSSO("sales", "profile")
	if v := must(f.admin.CallTargets(ctx, p.CallTargetQuery{Scope: "application"})); len(v.Items) != 1 || v.Items[0].ID != app.client.ID {
		t.Fatal(v)
	}
	must(f.admin.SetCallLimit(ctx, p.CallLimitInput{Scope: "application", Target: app.client.ID, PerDay: 2}))
	tok := admin.authorizeSSO(app)
	consumer := &federationBrowser{t: t, app: f.app, authorization: "Bearer " + tok.Token}
	consumer.send("GET", "/v1/oauth/userinfo", nil, 200, nil)
	consumer.send("GET", "/v1/oauth/userinfo", nil, 429, nil)
	usage := must(f.admin.AccessUsage(ctx, p.UsageQuery{Scope: "application", Target: app.client.ID}))
	if len(usage.Items) != 2 || usage.Items[0].Operation != "OAuthUserInfo" || usage.Items[0].Rejected != 1 || usage.Items[1].Success != 1 {
		t.Fatal("未按应用汇总", usage)
	}
}

func TestAPIOrigins(t *testing.T) {
	const web = "https://app.example"
	f := start(t, func(cfg *Config) { cfg.Modules = []string{"apikeys", "gateway"}; cfg.APIOrigins = []string{web} })
	a := f.admin
	svc := must(a.CreateService(ctx, p.NewServiceAccount{Name: "报表", Role: "user", Unit: "root"}))
	key := must(a.CreateCredential(ctx, p.NewCredential{Name: "清单", UserID: svc.ID, Scopes: []string{"Files"}, PerMinute: 10, PerDay: 10, ExpiresAt: f.clock.Load() + 3600}))
	call := func(method, origin, path, extra string, status int) {
		t.Helper()
		r := httptest.NewRequest(method, "http://127.0.0.1"+path, nil)
		r.RemoteAddr = "127.0.0.1:7812"
		r.Header.Set("Origin", origin)
		r.Header.Set("Sec-Fetch-Site", "cross-site")
		if method == "OPTIONS" {
			r.Header.Set("Access-Control-Request-Method", "GET")
			r.Header.Set("Access-Control-Request-Headers", "authorization,content-type"+extra)
		} else {
			if extra != "" {
				r.Header.Set("Cookie", extra)
			}
			r.Header.Set("Authorization", "Bearer "+key.Secret)
		}
		w := httptest.NewRecorder()
		f.app.ServeHTTP(w, r)
		if w.Code != status || (w.Header().Get("Access-Control-Allow-Origin") == web) != (status < 300) || w.Header().Get("Access-Control-Allow-Credentials") != "" {
			t.Fatal("跨站调用规则不符", method, origin, path, w.Code)
		}
	}
	call("OPTIONS", web, "/v1/files", "", 204)
	call("GET", web, "/v1/files", "", 200)
	call("OPTIONS", web, "/v1/session", "", 403)
	call("OPTIONS", web, "/v1/files", ",x-new-header", 403)
	call("GET", web, "/v1/files", "a=b", 403)
	call("GET", "https://other.example", "/v1/files", "", 403)
	for _, badOrigin := range []string{"*", "https://*.example", "http://app.example", "https://app.example/", "null"} {
		cfg := Config{APIOrigins: []string{badOrigin}}
		if cfg.prepareOrigins(false) == nil {
			t.Fatal("不应接受来源", badOrigin)
		}
	}
}
