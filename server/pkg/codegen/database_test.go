package codegen_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/blob"
	"github.com/Awuqing/YiSurKit/server/pkg/codegen"
	"github.com/Awuqing/YiSurKit/server/pkg/platform"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/sdk"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

type localServer struct{ http.Handler }

func (s localServer) RoundTrip(r *http.Request) (*http.Response, error) {
	req := r.Clone(r.Context())
	req.RemoteAddr = "127.0.0.1:45670"
	if req.Body == nil {
		req.Body = http.NoBody
	}
	defer req.Body.Close()
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w.Result(), nil
}

// TestDatabaseGeneration 默认使用临时 SQLite。外部联调仅接受显式指定的独占空库，
// 不清库、不覆盖已有表。只编译固定样例，绝不编译用户配置的允许清单或上传的归档。
func TestDatabaseGeneration(t *testing.T) {
	if testing.Short() {
		t.Skip("短测试跳过数据库端到端验收")
	}
	o := storage.Options{
		Driver: storage.Dialect(os.Getenv("YISURKIT_CODEGEN_TEST_DRIVER")),
		DSN:    os.Getenv("YISURKIT_CODEGEN_TEST_DSN"),
	}
	if o.Driver == "" && o.DSN == "" {
		o.Driver, o.DSN = storage.SQLite, filepath.Join(t.TempDir(), "generator.db")
	} else if (o.Driver != storage.MySQL && o.Driver != storage.PostgreSQL) || o.DSN == "" {
		t.Fatal("外部测试须同时指定 mysql 或 postgres 驱动和独占空库的 DSN")
	}
	ctx := context.Background()
	db, err := storage.OpenWithOptions(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	check := map[storage.Dialect]string{
		storage.SQLite:     "SELECT count(*) FROM sqlite_schema",
		storage.MySQL:      "SELECT IF(DATABASE() IS NULL,1,count(*)) FROM information_schema.tables WHERE table_schema=DATABASE()",
		storage.PostgreSQL: "SELECT CASE WHEN current_schema() IS NULL THEN 1 ELSE count(*) END FROM pg_catalog.pg_class WHERE relnamespace=current_schema()::regnamespace",
	}
	var count int
	if err := db.QueryRowContext(ctx, check[o.Driver]).Scan(&count); err != nil || count != 0 {
		t.Fatal("仅可在独立、可读取的空数据库或空 schema 中运行生成器联调")
	}
	files, err := blob.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := platform.Config{
		DatabaseOptions: o, AdminPhone: "19900000001", Files: files, Local: true, InspectTables: []string{"sample_items"},
		// 随后从 ZIP 启动的扩展测试会重新登录同一管理员，两个会话间隔超过验证码冷却期。
		Clock: func() time.Time { return time.Now().Add(-2 * time.Minute) },
	}
	app, err := platform.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	key, err := o.Driver.Identifier("order")
	if err != nil {
		t.Fatal(err)
	}
	exec := func(query string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TABLE sample_items (
		external_id BIGINT PRIMARY KEY, display_name VARCHAR(32) NOT NULL UNIQUE,
		quantity BIGINT NOT NULL, ratio DECIMAL(18,4), active BOOLEAN NOT NULL, due_date DATE,
		notes VARCHAR(4096), ` + key + ` VARCHAR(64), owner_id TEXT,
		computed BIGINT GENERATED ALWAYS AS (quantity * 2) STORED,
		UNIQUE(quantity,ratio))`)
	if o.Driver == storage.MySQL {
		exec(`CREATE UNIQUE INDEX prefix_unique ON sample_items(notes(16))`)
	} else {
		exec(`CREATE UNIQUE INDEX partial_unique ON sample_items(notes) WHERE active`)
		exec(`CREATE UNIQUE INDEX expression_unique ON sample_items(lower(notes))`)
	}
	exec(`CREATE VIEW sample_view AS SELECT display_name FROM sample_items`)
	exec(`CREATE TABLE unsupported(payload ` + map[storage.Dialect]string{storage.SQLite: "BLOB", storage.MySQL: "BLOB", storage.PostgreSQL: "BYTEA"}[o.Driver] + `)`)
	exec(`INSERT INTO sample_items(external_id,display_name,quantity,active) VALUES(1,'not_in_preview',0,true)`)
	for _, name := range []string{"missing", "sample_view", "unsupported", "gen_sample_items", "kit_units", "users", "sessions", "challenges", "idempotency", "audit_logs", "public.sample_items"} {
		var val *codegen.ValidationError
		want := "invalid_table"
		if name == "unsupported" {
			want = "unsupported_column"
		}
		if _, err := codegen.Inspect(ctx, db, []string{name}); !errors.As(err, &val) || val.Code != want {
			t.Fatalf("不允许的来源 %s 未被拒绝或发生查询错误 %v", name, err)
		}
	}
	client, err := sdk.NewWithTransport("http://127.0.0.1", localServer{app})
	if err != nil {
		t.Fatal(err)
	}
	challenge, err := client.Challenge(ctx, p.ChallengeRequest{Phone: cfg.AdminPhone})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Login(ctx, p.LoginRequest{Phone: cfg.AdminPhone, ChallengeID: challenge.ChallengeID, Code: challenge.LocalCode}); err != nil {
		t.Fatal(err)
	}
	templates, err := client.Templates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	items := templates.Items
	if len(items) != 1 || len(items[0].Fields) != 7 {
		t.Fatalf("表元信息不符 %v", items)
	}
	spec := items[0]
	for i, want := range []struct {
		name, kind       string
		length           int
		required, unique bool
	}{
		{"display_name", "text", 32, true, true}, {"quantity", "integer", 0, true, false},
		{"ratio", "decimal", 0, false, false}, {"active", "boolean", 0, true, false},
		{"due_date", "date", 0, false, false}, {"notes", "text", 4096, false, false}, {"order", "text", 64, false, false},
	} {
		got := spec.Fields[i]
		if got.Name != want.name || got.Kind != want.kind || got.Required != want.required || got.MaxLength != want.length || got.Unique != want.unique {
			t.Fatalf("列 %d 元数据不符 %+v", i, got)
		}
		spec.Fields[i].Searchable = true
	}
	spec.Fields[5].Unique = true
	preview, err := client.Preview(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	if local, err := codegen.Preview(spec); err != nil || !reflect.DeepEqual(local, preview) {
		t.Fatal("本地生成与 HTTP 预览不一致")
	}
	for _, file := range preview.Files {
		if strings.Contains(file.Content, "not_in_preview") {
			t.Fatal("生成内容含来源表数据")
		}
	}
	download, err := client.Archive(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	if local, err := codegen.Archive(spec); err != nil || download.Filename != codegen.Filename(spec) || !bytes.Equal(download.Data, local) {
		t.Fatal("HTTP 下载与本地归档不一致")
	}
	codegen.VerifyPackages(t, map[string][]byte{"sample_items": download.Data}, &o, databaseTest)
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM sample_items WHERE display_name='not_in_preview'").Scan(&count); err != nil || count != 1 {
		t.Fatal("不应修改来源表")
	}
}

// 仅注入临时验收目录。正式下载的测试仍然只访问自身的临时 SQLite。
const databaseTest = `package gensampleItems

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/Awuqing/YiSurKit/server/pkg/blob"
	"github.com/Awuqing/YiSurKit/server/pkg/platform"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func TestSelectedDatabase(t *testing.T) {
	ctx := context.Background()
	o := storage.Options{Driver: storage.Dialect(os.Getenv("YISURKIT_CODEGEN_TEST_DRIVER")), DSN: os.Getenv("YISURKIT_CODEGEN_TEST_DSN")}
	files, err := blob.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := platform.Config{DatabaseOptions: o, AdminPhone: "19900000001", Files: files, Local: true, Extensions: []platform.Extension{Extension()}, InspectTables: []string{"sample_items"}}
	app, err := platform.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	// 用原生连接执行 CRUD，确保生成的 SQL 不依赖宿主额外转换问号或双引号。
	db, err := storage.OpenWithOptions(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	verifyResource(t, db)
	verifyExtension(t, app, cfg.AdminPhone)
	mux := http.NewServeMux()
	allow := func(*http.Request, string) bool { return true }
	resolve := func(*http.Request) (string, string, string, bool) { return "edge", "leaf", "self", true }
	if err := register(mux, db, allow, resolve); err != nil {
		t.Fatal(err)
	}
	call := func(method, path string, in, out any, status int) {
		t.Helper()
		body, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(method, Route+path, strings.NewReader(string(body)))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s got %d, want %d", method, path, w.Code, status)
		}
		if out != nil {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
	const max int64 = 9007199254740991
	prefix := strings.Repeat("字🙂", 2045) + "\\x%_"
	input := map[string]any{"quantity": max, "active": false, "order": "关键字", "ratio": -12.25, "dueDate": "2026-12-31"}
	for _, s := range []string{"甲", "乙"} {
		input["displayName"], input["notes"] = s, prefix+s+"!"
		var row Record
		call("POST", "", input, &row, 200)
		if row.FNotes == nil || *row.FNotes != input["notes"] || row.FQuantity == nil || *row.FQuantity != max || row.FActive == nil || *row.FActive {
			t.Fatal("长文本、布尔值或整数未正确往返")
		}
	}
	input["displayName"] = "丙"
	call("POST", "", input, nil, 409)
	input["notes"] = prefix + "超长!"
	call("POST", "", input, nil, 400)
	for _, s := range []string{"%_甲", "9007199254740991", "关键字", "-12.25", "2026-12-31"} {
		var list List
		call("GET", "?limit=1&q="+url.QueryEscape(s), nil, &list, 200)
		want := 2
		if s == "%_甲" {
			want = 1
		}
		if list.Total != want || len(list.Items) != 1 {
			t.Fatalf("搜索 %q 失败，命中 %d", s, list.Total)
		}
	}
	delete(input, "notes")
	for _, s := range []string{"丙", "丁"} {
		input["displayName"] = s
		var row Record
		call("POST", "", input, &row, 200)
		if row.FNotes != nil {
			t.Fatal("可选唯一列应允许多个 NULL")
		}
	}
}
`
