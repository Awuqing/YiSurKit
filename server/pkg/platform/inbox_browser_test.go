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

	"github.com/Awuqing/YiSurKit/server/pkg/notify"
)

func TestMessageBrowser(t *testing.T) {
	testFeatureBrowser(t, "YISURKIT_MESSAGES_TEST_WEB", "messages", "messages")
}

// 只运行本机构建的静态页面。未配置任何对外渠道。
func testFeatureBrowser(t *testing.T, env, feature string, modules ...string) {
	web := os.Getenv(env)
	if web == "" || testing.Short() {
		t.Skip("未指定本机构建的 Web 目录")
	}
	var handler http.Handler
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { handler.ServeHTTP(w, r) }))
	defer server.Close()
	cfg := newConfig(t)
	cfg.Origin = "http://" + server.Listener.Addr().String()
	cfg.Modules = modules
	if feature == "messages" {
		local := notify.SenderFunc(func(context.Context, notify.Message) error { return nil })
		cfg.Senders = map[string]notify.Sender{"push": local, "sms": local, "sms_backup": local}
	}
	app := must(Open(ctx, cfg))
	defer app.Close()
	handler = must(app.WithWeb(filepath.Join(web, "dist")))
	server.Start()
	runner, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	command := exec.CommandContext(runner, "node", "src/features/"+feature+"/acceptance.mjs", server.URL)
	command.Dir = web
	command.Env = append(os.Environ(), "DEBUG=")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("%s 验收失败 %v\n%s", feature, err, output)
	}
}
