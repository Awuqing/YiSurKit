package platform

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/outbox"
)

func TestFederationSSOBrowser(t *testing.T) {
	web := os.Getenv("YISURKIT_FEDERATION_TEST_WEB")
	if web == "" || testing.Short() {
		t.Skip("未开启 SSO 通知浏览器验收")
	}
	t.Setenv("YISURKIT_SSO_TARGETS", "")
	var handler http.Handler
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { handler.ServeHTTP(w, r) }))
	defer server.Close()
	cfg := newConfig(t)
	cfg.Origin = "http://" + server.Listener.Addr().String()
	cfg.Modules = []string{"federation"}
	var now atomic.Int64
	now.Store(time.Now().Unix())
	cfg.Clock = func() time.Time { return time.Unix(now.Load(), 0) }
	app := must(Open(ctx, cfg))
	defer func() { _ = app.Close() }()
	admin := &federationBrowser{t: t, app: app}
	admin.sms(owner, "", 200)
	target := admin.registerSSO("reports", "profile")
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("YISURKIT_SSO_TARGETS", "reports")
	app = must(Open(ctx, cfg))
	admin.app = app
	target.trustTestServer(app)
	grant := admin.authorizeSSO(target)
	admin.send("DELETE", "/v1/session/tokens", nil, 200, nil)
	target.reject.Store(true)
	x := app.federation().sso
	x.queue = must(outbox.Open(ctx, app.db, ssoTopic, outbox.Options{PollInterval: 20 * time.Millisecond, MaxFailures: 1}))
	now.Add(62)
	run, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	consumeSSO(run, app)
	dead := admin.waitSSO(target.client.ID, "dead", 1)[0]
	target.reject.Store(false)
	handler = must(app.WithWeb(filepath.Join(web, "dist")))
	server.Start()
	cmd := exec.CommandContext(run, "node", "src/features/federation/sso_acceptance.mjs", server.URL)
	cmd.Env = append(os.Environ(), "DEBUG=")
	cmd.Dir = web
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("SSO 通知浏览器验收失败 %v\n%s", err, output)
	}
	target.assertEvents(t, 2, map[string]string{dead.ID: ssoLogout + "." + grant.SID})
}
