package platform

import (
	"context"
	"database/sql"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
	"sync/atomic"
	"testing"
)

func TestResourcePermissions(t *testing.T) {
	opts := systemTestOptions(t, "YISURKIT_RESOURCE_TEST")
	var object atomic.Int64
	plugin := Plugin{Key: "warehouse", Title: "仓储", Version: "1.0.0", Resources: []Resource{{Kind: p.ResourceKind{Key: "warehouse_device", Name: "设备", Actions: []p.ResourceAction{{Key: "inspect", Name: "查看"}, {Key: "mark", Name: "登记"}}}, Lookup: func(_ context.Context, db storage.Reader, id string) (string, string, error) {
		if id != "A-1" {
			return "", "", NotFound()
		}
		if object.Load() != 0 {
			return "新设备", "2026-2", nil
		}
		return "样机", "2026-1", nil
	}}}, APIs: []API{
		Handle("InspectDevice", "GET", "/device/{id}", "session", "查看设备", func(c Call, _ p.Empty) (p.Empty, error) {
			return p.Empty{}, c.RequireResource(nil, "warehouse_device", c.Path("id"), "inspect")
		}),
		Handle("MarkDevice", "POST", "/device/{id}", "session", "登记设备", func(c Call, _ p.Empty) (p.Empty, error) {
			return p.Empty{}, c.Write(c.Path("id"), func(tx *sql.Tx) error { return c.RequireResource(tx, "warehouse_device", c.Path("id"), "mark") })
		}),
	}}
	f := start(t, func(cfg *Config) {
		cfg.Plugins = []Plugin{plugin}
		cfg.Modules = []string{"warehouse", "organization", "oxs"}
		if opts.Driver != "" {
			cfg.Database = ""
			cfg.DatabaseOptions = opts
			cfg.RequireEmptyDatabase = true
		}
	})
	a := f.admin
	file := must(a.Upload(ctx, p.Upload{Name: "清单.txt", Data: []byte("notice")}))
	otherFile := must(a.Upload(ctx, p.Upload{Name: "另一份.txt", Data: []byte("other")}))
	user, session := f.login("19900011321")
	second, _ := f.login("19900011322")
	if list := must(a.GrantableFiles(ctx, p.FileQuery{Name: "清单"})); list.Total != 1 || list.Items[0].ID != file.ID {
		t.Fatal("未列出可授权文件", list)
	}
	read := func(ok bool) {
		t.Helper()
		v, err := user.Download(ctx, file.ID)
		if ok {
			if err != nil || string(v.Data) != "notice" || v.File.CanDelete {
				t.Fatal("文件只读授权", err)
			}
		} else {
			wantCode(t, err, "not_found")
		}
	}
	read(false)
	now := f.clock.Load()
	in := p.ResourceGrantInput{Kind: "file", Action: "read", ResourceID: file.ID, Subject: "user", SubjectID: session.User.ID, Reason: "审阅", Starts: now + 2, Ends: now + 4}
	g := must(a.GrantResource(ctx, in))
	if g.Name != file.Name || g.Recipient == "" {
		t.Fatal(g)
	}
	read(false)
	f.clock.Add(2)
	read(true)
	_, err := user.DeleteFile(ctx, file.ID)
	wantCode(t, err, "forbidden")
	_, err = user.Download(ctx, otherFile.ID)
	wantCode(t, err, "not_found")
	_, err = second.Download(ctx, file.ID)
	wantCode(t, err, "not_found")
	_, err = user.GrantResource(ctx, in)
	wantCode(t, err, "forbidden")
	f.clock.Add(2)
	read(false)
	in.Starts = 0
	in.Ends = 0
	g = must(a.GrantResource(ctx, in))
	read(true)
	if v := must(a.ResourceGrants(ctx, p.ResourceGrantQuery{SubjectID: session.User.ID, ResourceID: file.ID})); v.Total != 1 || len(v.Kinds) != 2 {
		t.Fatal("续签或查询", v)
	}
	must(a.RevokeResource(ctx, g.ID))
	read(false)
	// 资源操作与接口权限独立，主角色共享只授予已选操作。
	m := moduleLogin(t, f.url, "19900011323")
	path := "/v1/plugins/warehouse/device/A-1"
	m.call(t, "GET", path, "", 403, nil)
	in = p.ResourceGrantInput{Kind: "warehouse_device", ResourceID: "A-1", Action: "inspect", Subject: "role", SubjectID: "user", Reason: "查看"}
	must(a.GrantResource(ctx, in))
	m.call(t, "GET", path, "", 200, nil)
	m.call(t, "GET", "/v1/plugins/warehouse/device/A-2", "", 403, nil)
	m.call(t, "POST", path, "{}", 403, nil)
	in.Action = "mark"
	must(a.GrantResource(ctx, in))
	m.call(t, "POST", path, "{}", 200, nil)
	object.Add(1)
	m.call(t, "GET", path, "", 403, nil)
	m.call(t, "POST", path, "{}", 403, nil)
}

func TestFileGrantWithoutOXS(t *testing.T) {
	f := start(t, func(cfg *Config) { cfg.Modules = []string{"organization"} })
	file := must(f.admin.Upload(ctx, p.Upload{Name: "图例.txt", Data: []byte("file")}))
	user, s := f.login("19900011324")
	if must(user.Files(ctx, p.FileQuery{})).Total != 0 {
		t.Fatal("误共享")
	}
	grant := must(f.admin.GrantResource(ctx, p.ResourceGrantInput{Kind: "file", Action: "read", ResourceID: file.ID, Subject: "user", SubjectID: s.User.ID, Reason: "合作"}))
	if must(user.Files(ctx, p.FileQuery{})).Total != 1 || must(user.Download(ctx, file.ID)).File.CanDelete {
		t.Fatal("普通文件授权")
	}
	must(f.admin.RevokeResource(ctx, grant.ID))
	if must(user.Files(ctx, p.FileQuery{})).Total != 0 {
		t.Fatal("未撤销")
	}
}
