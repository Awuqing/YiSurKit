package sdk

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPluginTransport(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/plugins/notes/items" || r.URL.Query().Get("page") != "2" || r.Method != "GET" || r.Header.Get("Authorization") != "Bearer sample" {
			t.Error("插件路径、参数或凭据错误")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"total":2}`))
	}))
	defer server.Close()
	c, err := NewBearer(server.URL, "sample")
	if err != nil {
		t.Fatal(err)
	}
	type reply struct {
		Total int `json:"total"`
	}
	out, err := Plugin[reply](context.Background(), c, "notes", "GET", "/items", struct {
		Page int `json:"page"`
	}{2})
	if err != nil || out.Total != 2 {
		t.Fatal(out, err)
	}
	for _, bad := range []string{"/../session", "/items?secret", "/%2E%2E/", "/{x}", "//test", ""} {
		if _, err = Plugin[reply](context.Background(), c, "notes", "GET", bad, nil); err == nil {
			t.Error(bad)
		}
	}
	if _, err = Plugin[reply](context.Background(), c, "notes", "GET", "/items", 1); err == nil {
		t.Fatal("查询必须为结构体")
	}
}
