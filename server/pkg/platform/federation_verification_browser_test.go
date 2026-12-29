package platform

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func TestDeliveryFactorBrowser(t *testing.T) {
	web := os.Getenv("YISURKIT_FEDERATION_TEST_WEB")
	if web == "" || testing.Short() {
		t.Skip("未启用验证渠道浏览器测试")
	}
	var handler http.Handler
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { handler.ServeHTTP(w, r) }))
	defer server.Close()
	cfg := newConfig(t)
	cfg.Origin = "http://" + server.Listener.Addr().String()
	cfg.Modules = []string{"federation", "messages"}
	app := must(Open(ctx, cfg))
	defer app.Close()
	for i, method := range []string{"sms", "email"} {
		a := &federationBrowser{t: t, app: app}
		a.sms([]string{"13881000231", "13881000232"}[i], "", 200)
		a.send("PUT", "/v1/session/account", p.AccountCredentials{Account: "local_" + method, Password: "Verification-Example-2040"}, 200, nil)
		if method == "email" {
			a.send("PUT", "/v1/session/email", a.email("local-factor@example.test", "bind"), 200, nil)
		}
	}
	handler = must(app.WithWeb(filepath.Join(web, "dist")))
	server.Start()
	run, cancel := context.WithTimeout(context.Background(), 100*time.Second)
	defer cancel()
	command := exec.CommandContext(run, "node", "src/features/federation/verification_acceptance.mjs", server.URL)
	command.Dir = web
	command.Env = append(os.Environ(), "DEBUG=")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("二次验证浏览器验收失败 %v\n%s", err, output)
	}
}
