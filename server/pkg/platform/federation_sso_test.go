package platform

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/events"
	"github.com/Awuqing/YiSurKit/server/pkg/federation"
	"github.com/Awuqing/YiSurKit/server/pkg/outbox"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

type ssoTestApp struct {
	name, scope, callback string
	client                p.OAuthAppSecret
	sink                  *httptest.Server
	reject                atomic.Bool
	mu                    sync.Mutex
	received              map[string]events.Event
	calls                 int
}

func (f *federationBrowser) registerSSO(name, scope string) *ssoTestApp {
	t := f.t
	a := &ssoTestApp{name: name, scope: scope, callback: "https://" + name + ".example/callback", received: map[string]events.Event{}}
	f.send("POST", "/v1/security/apps", p.OAuthAppChange{Name: name, RedirectURI: a.callback, Scope: scope, Enabled: true}, 200, &a.client)
	key := random(32)
	a.sink = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		v, verify := events.Verify(r.Header, body, []byte(key), time.Now())
		if err != nil || verify != nil || v.Version != 1 || len(v.ResourceID) != 22 || v.Name != ssoProfile && v.Name != ssoLogout || strings.Contains(string(body), "@") || strings.Contains(string(body), a.client.ID) {
			t.Error("签名、事件类型或正文范围不正确")
			w.WriteHeader(400)
			return
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		if prior, ok := a.received[v.ID]; ok && prior != v {
			t.Error("重试更改了原始事件")
		}
		a.calls++
		// 接收方完成处理但响应失败时，按事件 ID 幂等去重。
		a.received[v.ID] = v
		if a.reject.Load() {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(202)
	}))
	t.Cleanup(a.sink.Close)
	prefix := "YISURKIT_SSO_" + strings.ToUpper(name) + "_"
	t.Setenv(prefix+"CLIENT_ID", a.client.ID)
	t.Setenv(prefix+"SECRET", key)
	t.Setenv(prefix+"URL", a.sink.URL)
	return a
}
func (a *ssoTestApp) trustTestServer(app *Server) {
	x := app.federation().sso
	target := x.targets[a.client.ID]
	target.target.Transport = a.sink.Client().Transport
	x.targets[a.client.ID] = target
}

type appToken struct {
	Token string `json:"access_token"`
	SID   string `json:"sid"`
}

func (f *federationBrowser) authorizeSSO(app *ssoTestApp) appToken {
	verifier := random(32)
	state := random(24)
	q := url.Values{"response_type": {"code"}, "scope": {app.scope}, "client_id": {app.client.ID}, "state": {state}, "redirect_uri": {app.callback}, "code_challenge": {federation.Challenge(verifier)}, "code_challenge_method": {"S256"}}
	dest := must(url.Parse(f.send("GET", "/v1/oauth/authorize?"+q.Encode(), nil, 303, nil).Header.Get("Location")))
	var out p.OAuthRedirect
	f.send("POST", "/v1/session/consent", p.AuthorizationDecision{Request: dest.Query().Get("sso"), Allow: true}, 200, &out)
	callback := must(url.Parse(out.URL))
	if callback.Query().Get("state") != state {
		f.t.Fatal("授权状态不一致")
	}
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {app.client.ID}, "client_secret": {app.client.Secret}, "redirect_uri": {app.callback}, "code": {callback.Query().Get("code")}, "code_verifier": {verifier}}
	other := &federationBrowser{t: f.t, app: f.app}
	var token appToken
	other.send("POST", "/v1/oauth/token", form, 200, &token)
	return token
}
func (a *ssoTestApp) assertEvents(t *testing.T, calls int, expected map[string]string) {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.calls != calls || len(a.received) != len(expected) {
		t.Fatalf("%s 投递次数或去重记录数异常 %d / %d", a.name, a.calls, len(a.received))
	}
	for id, v := range a.received {
		if expected[id] != v.Name+"."+v.ResourceID {
			t.Fatalf("%s 收到错误的事件", a.name)
		}
	}
}
func (f *federationBrowser) waitSSO(client, state string, total int) []p.SSODelivery {
	f.t.Helper()
	until := time.Now().Add(6 * time.Second)
	for {
		var history p.SSODeliveries
		f.send("GET", "/v1/security/sso/events?clientId="+client+"&state="+state, nil, 200, &history)
		if history.Total == total && len(history.Items) == total {
			return history.Items
		}
		if time.Now().After(until) {
			f.t.Fatalf("通知状态 %s 记录数 %d，预期 %d", state, history.Total, total)
		}
		time.Sleep(30 * time.Millisecond)
	}
}

// 使用专用空库和两个本地 TLS 接收端，未启用可选 events 模块。
func TestFederationSSO(t *testing.T) {
	t.Setenv("YISURKIT_SSO_TARGETS", "")
	cfg := newConfig(t)
	cfg.Modules = []string{"federation"}
	var now atomic.Int64
	now.Store(time.Now().Unix())
	cfg.Clock = func() time.Time { return time.Unix(now.Load(), 0) }
	if opts := systemTestOptions(t, "YISURKIT_SSO_TEST"); opts.Driver != "" {
		cfg.RequireEmptyDatabase = true
		cfg.DatabaseOptions = opts
		cfg.Database = ""
	}
	app := must(Open(ctx, cfg))
	defer func() { _ = app.Close() }()
	admin := &federationBrowser{t: t, app: app}
	first := admin.sms(owner, "", 200)
	a, b := admin.registerSSO("sales", "profile email"), admin.registerSSO("reports", "profile")
	if tok := admin.authorizeSSO(b); tok.SID != "" {
		t.Fatal("未启用通知的应用收到额外字段")
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}

	cfg.RequireEmptyDatabase = false
	t.Setenv("YISURKIT_SSO_TARGETS", "sales,reports")
	app = must(Open(ctx, cfg))
	admin.app = app
	for _, target := range []*ssoTestApp{a, b} {
		target.trustTestServer(app)
	}
	x := app.federation().sso
	x.queue = must(outbox.Open(ctx, app.db, ssoTopic, outbox.Options{PollInterval: 10 * time.Millisecond, RetryDelay: 15 * time.Millisecond, MaxFailures: 2}))
	var apps p.OAuthApps
	admin.send("GET", "/v1/security/apps", nil, 200, &apps)
	if len(apps.Items) != 2 || !apps.Items[0].SignedEvents || !apps.Items[1].SignedEvents {
		t.Fatal("未呈现已配置的应用")
	}
	ta, tb := admin.authorizeSSO(a), admin.authorizeSSO(b)
	if ta.SID == tb.SID || len(ta.SID) != 22 || len(tb.SID) != 22 {
		t.Fatal("应用间授权标识未隔离")
	}
	consumer := &federationBrowser{t: t, app: app}
	profile := func(tok appToken, status int) map[string]any {
		var v map[string]any
		consumer.authorization = "Bearer " + tok.Token
		consumer.send("GET", "/v1/oauth/userinfo", nil, status, &v)
		consumer.authorization = ""
		return v
	}
	if profile(ta, 200)["sub"] == profile(tb, 200)["sub"] {
		t.Fatal("应用间用户标识未隔离")
	}
	const email = "member@example.org"
	var person p.User
	admin.send("PUT", "/v1/session/profile", p.Profile{Revision: first.User.Revision, Name: first.User.Name, Email: email}, 200, &person)
	if profile(ta, 200)["email"] != email || profile(tb, 200)["email"] != nil {
		t.Fatal("邮箱授权范围不正确")
	}
	a.reject.Store(true)
	now.Add(4)
	for _, r := range concurrentCalls(func() (bool, error) { return true, app.checkWatches(ctx) }) {
		if r.err != nil {
			t.Fatal(r.err)
		}
	}
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	consumeSSO(run, app)
	consumeSSO(run, app)
	dead := admin.waitSSO(a.client.ID, "dead", 1)[0]
	if dead.Event != ssoProfile || dead.Attempts != 2 || dead.Status != 503 {
		t.Fatal("投递重试状态有误")
	}
	a.assertEvents(t, 2, map[string]string{dead.ID: ssoProfile + "." + ta.SID})
	b.assertEvents(t, 0, nil)
	a.reject.Store(false)
	admin.send("POST", "/v1/security/sso/events/"+dead.ID+"/retry", p.Empty{}, 200, nil)
	sent := admin.waitSSO(a.client.ID, "sent", 1)[0]
	if sent.ID != dead.ID || sent.Status != 202 || sent.Attempts != 3 {
		t.Fatal("人工重试未保留原事件标识和累计次数")
	}
	revoke := func(client p.OAuthAppSecret, token appToken) {
		consumer.send("POST", "/v1/oauth/revoke", url.Values{"client_id": {client.ID}, "client_secret": {client.Secret}, "token": {token.Token}}, 200, nil)
	}
	revoke(b.client, ta)
	profile(ta, 200)
	revoke(a.client, ta)
	profile(ta, 401)
	profile(tb, 200)
	now.Add(4)
	if err := app.checkWatches(ctx); err != nil {
		t.Fatal(err)
	}
	sent2 := admin.waitSSO(a.client.ID, "sent", 2)
	a.assertEvents(t, 4, map[string]string{dead.ID: ssoProfile + "." + ta.SID, sent2[0].ID: ssoLogout + "." + ta.SID})
	b.assertEvents(t, 0, nil)
	// 持有会话的浏览器退出后，即使数据库已级联删除授权，等待投递的退出记录仍可恢复。
	admin.send("DELETE", "/v1/session", nil, 200, nil)
	profile(tb, 401)
	now.Add(61)
	admin.sms(owner, "", 200)
	bsent := admin.waitSSO(b.client.ID, "sent", 1)[0]
	b.assertEvents(t, 1, map[string]string{bsent.ID: ssoLogout + "." + tb.SID})
	_ = admin.waitSSO("", "sent", 3)
}

func TestFederationSSOExpiry(t *testing.T) {
	t.Setenv("YISURKIT_SSO_TARGETS", "")
	cfg := newConfig(t)
	cfg.Modules = []string{"federation"}
	var now atomic.Int64
	now.Store(time.Now().Unix())
	cfg.Clock = func() time.Time { return time.Unix(now.Load(), 0) }
	app := must(Open(ctx, cfg))
	defer func() { _ = app.Close() }()
	admin := &federationBrowser{t: t, app: app}
	first := admin.sms(owner, "", 200)
	target := admin.registerSSO("portal", "profile")
	t.Setenv("YISURKIT_SSO_TARGETS", "portal")
	t.Run("reject-shared-key", func(t *testing.T) {
		t.Setenv("YISURKIT_SSO_PORTAL_SECRET", target.client.Secret)
		if _, err := setupSSO(ctx, app); err != errSSOTarget {
			t.Fatal("不应复用应用密钥")
		}
	})
	t.Run("reject-duplicate", func(t *testing.T) {
		t.Setenv("YISURKIT_SSO_TARGETS", "portal,portal")
		if _, err := setupSSO(ctx, app); err != errSSOTarget {
			t.Fatal("同一接收端不能重复配置")
		}
	})
	reopen := func() {
		if err := app.Close(); err != nil {
			t.Fatal(err)
		}
		app = must(Open(ctx, cfg))
		admin.app = app
		target.trustTestServer(app)
	}
	reopen()
	grant := admin.authorizeSSO(target)
	admin.send("PUT", "/v1/session/profile", p.Profile{Revision: first.User.Revision, Name: "新的昵称"}, 200, nil)
	now.Add(4)
	if err := app.checkWatches(ctx); err != nil {
		t.Fatal(err)
	}
	_ = admin.waitSSO(target.client.ID, "pending", 1)
	// 服务重启时，已过期的授权只需通知退出，延迟的资料同步应跳过。
	now.Add(accessLifetime + 1)
	reopen()
	if err := app.checkWatches(ctx); err != nil {
		t.Fatal(err)
	}
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	consumeSSO(run, app)
	old := admin.waitSSO(target.client.ID, "skipped", 1)[0]
	final := admin.waitSSO(target.client.ID, "sent", 1)[0]
	if old.Event != ssoProfile || final.Event != ssoLogout {
		t.Fatal("迟到的资料通知没有正确跳过")
	}
	target.assertEvents(t, 1, map[string]string{final.ID: ssoLogout + "." + grant.SID})
}
