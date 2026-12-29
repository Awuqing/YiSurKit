package platform

import (
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestTypeScriptClient(t *testing.T) {
	entry := os.Getenv("YISURKIT_SDK_ENTRY")
	if entry == "" {
		t.Skip("使用 make verify 联调已编译的 TypeScript SDK")
	}
	cfg := newConfig(t)
	srv := must(Open(ctx, cfg))
	defer srv.Close()
	httpServer := httptest.NewServer(srv)
	defer httpServer.Close()
	cmd := exec.Command("node", filepath.Join("..", "..", "..", "sdk", "typescript", "test", "workflow.mjs"))
	cmd.Env = append(os.Environ(), "YISURKIT_URL="+httpServer.URL, "YISURKIT_ADMIN_PHONE="+cfg.AdminPhone)
	if raw, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("TypeScript SDK: %v %s", e, raw)
	}
}
