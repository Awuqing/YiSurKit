package platform

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/pquerna/otp/totp"
)

// 指定已构建的本地 Web 可验收真实浏览器，再指定 SDK 目录可追加 Node MFA 测试。
func TestFederationDirectoryBrowser(t *testing.T) {
	web := os.Getenv("YISURKIT_FEDERATION_TEST_WEB")
	if web == "" || testing.Short() {
		t.Skip("未开启企业登录浏览器验证")
	}
	fixture := newDirectoryFixture(t)
	var handler http.Handler
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { handler.ServeHTTP(w, r) }))
	defer server.Close()
	cfg := newConfig(t)
	var skew atomic.Int64
	cfg.Clock = func() time.Time { return time.Now().Add(time.Duration(skew.Load()) * time.Second) }
	cfg.Origin = "http://" + server.Listener.Addr().String()
	cfg.Modules = []string{"federation"}
	app := must(Open(ctx, cfg))
	defer app.Close()
	handler = must(app.WithWeb(filepath.Join(web, "dist")))
	server.Start()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	script := "src/features/federation/directory_acceptance.mjs"
	run := func(mode, recovery string) {
		cmd := exec.CommandContext(ctx, "node", script, server.URL, fixture.issuer, mode)
		cmd.Dir = web
		cmd.Stdin = strings.NewReader(recovery)
		cmd.Env = append(os.Environ(), "DEBUG=")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("企业登录验证 %s 失败 %v\n%s", mode, err, output)
		}
	}
	run("browser", "")
	if os.Getenv("YISURKIT_DIRECTORY_TEST_SDK") != "" {
		// 第二个独立测试场景在一分钟短信冷却期后开始。
		skew.Store(61)
		admin := &federationBrowser{t: t, app: app}
		admin.sms(owner, "", 200)
		var setup p.FactorSetup
		admin.send("POST", "/v1/session/factor/setup", p.Empty{}, 200, &setup)
		admin.send("POST", "/v1/session/factor", p.OAuthFactor{OTP: must(totp.GenerateCode(setup.Secret, cfg.Clock()))}, 200, nil)
		run("sdk", setup.Recovery)
	}
}
