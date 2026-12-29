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

// 显式指定已构建并安装 Playwright 依赖的 Web 工作目录。测试无真实渠道配置。
func TestFederationBrowser(t *testing.T) {
	web := os.Getenv("YISURKIT_FEDERATION_TEST_WEB")
	if web == "" || testing.Short() {
		t.Skip("未启用统一认证浏览器测试")
	}
	t.Setenv("YISURKIT_OAUTH_GITHUB_ID", "sample-client")
	t.Setenv("YISURKIT_OAUTH_GITHUB_SECRET", "sample-secret")
	for _, p := range []string{"WECOM", "FEISHU", "DINGTALK"} {
		for _, v := range []string{"ID", "SECRET", "AGENT_ID"} {
			t.Setenv("YISURKIT_OAUTH_"+p+"_"+v, "")
		}
	}
	var handler http.Handler
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { handler.ServeHTTP(w, r) }))
	defer server.Close()
	cfg := newConfig(t)
	cfg.Origin = "http://" + server.Listener.Addr().String()
	cfg.Modules = []string{"federation"}
	app, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.federation().transport = simulatedProvider{}
	member := &federationBrowser{t: t, app: app}
	member.sms("13881000219", "", 200)
	member.send("PUT", "/v1/session/account", p.AccountCredentials{Account: "browser_guard", Password: "Web-Example-2032"}, 200, nil)
	handler, err = app.WithWeb(filepath.Join(web, "dist"))
	if err != nil {
		t.Fatal(err)
	}
	server.Start()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "node", "src/features/federation/acceptance.mjs", server.URL)
	command.Dir = web
	command.Env = append(os.Environ(), "DEBUG=")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("浏览器验收失败 %v\n%s", err, output)
	}
	member.send("GET", "/v1/session", nil, 401, nil)
}
