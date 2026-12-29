package platform

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func TestInstancePlugin(t *testing.T) {
	cfg := newConfig(t)
	var history []string
	cfg.Modules = []string{"library", "catalog"}
	cfg.Plugins = []Plugin{
		{Key: "library", Title: "借阅", Version: "1", Requires: []string{"catalog"}, Permissions: []p.Permission{{Key: "library.read", Name: "查询借阅"}}, APIs: []API{Handle("FindBook", "GET", "/book/{id}", "library.read", "查询图书", func(c Call, _ p.Empty) (p.Empty, error) {
			if c.Path("id") == "" {
				return p.Empty{}, NotFound()
			}
			return p.Empty{}, nil
		})}, Start: func(ctx context.Context, s Services) error { history = append(history, "library"); return nil }, Stop: func(Services) { history = append(history, "-library") }},
		{Key: "catalog", Title: "目录", Version: "1", Schema: func(d storage.Dialect) []storage.Migration {
			return []storage.Migration{{Version: 1, SQL: "CREATE TABLE sample_books(id VARCHAR(32) PRIMARY KEY)"}}
		}, Start: func(ctx context.Context, s Services) error {
			history = append(history, "catalog")
			_, err := s.DB.ExecContext(ctx, "INSERT INTO sample_books(id) VALUES('a')")
			return err
		}, Stop: func(Services) { history = append(history, "-catalog") }},
	}
	app := must(Open(ctx, cfg))
	if !slices.ContainsFunc(app.operations(), func(v Operation) bool { return v.Path == "/v1/plugins/library/book/{id}" }) {
		t.Fatal("未挂载插件")
	}
	r := httptest.NewRequest(http.MethodGet, "http://localhost/v1/plugins/library/book/a", nil)
	r.RemoteAddr = "127.0.0.1:9001"
	w := httptest.NewRecorder()
	app.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal("未调用统一认证")
	}
	_ = app.Close()
	_ = app.Close()
	if !slices.Equal(history, []string{"catalog", "library", "-library", "-catalog"}) {
		t.Fatal(history)
	}
	cfg.Plugins[1].Requires = []string{"library"}
	if _, err := Open(ctx, cfg); err == nil {
		t.Fatal("允许循环依赖")
	}
	cfg.Modules = []string{"library"}
	if _, err := Open(ctx, cfg); err == nil {
		t.Fatal("忽略未启用的依赖")
	}
}
