package platform

import (
	"fmt"
	"testing"

	"github.com/Awuqing/YiSurKit/server/pkg/codegen"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func TestRecycle(t *testing.T) {
	cfg := newConfig(t)
	if opts := systemTestOptions(t, "YISURKIT_RECYCLE_TEST"); opts.Driver != "" {
		cfg.Database = ""
		cfg.DatabaseOptions = opts
		cfg.RequireEmptyDatabase = true
	}
	cfg.Extensions = []Extension{liveExtension(codegen.Spec{Name: "products", Title: "商品", Fields: []codegen.Field{{Name: "title", Kind: "text", Label: "名称"}}})}
	app := must(Open(ctx, cfg))
	defer app.Close()
	b := federationBrowser{t: t, app: app}
	admin := b.sms(owner, "", 200)
	u := federationBrowser{t: t, app: app}
	author := u.sms("19900000002", "", 200)
	u.send("GET", "/v1/recycle", nil, 403, nil)
	const api = "/v1/generated/products"
	var record struct {
		ID, Revision int64
		Title        string
	}
	b.send("POST", api, map[string]string{"title": "测试商品"}, 200, &record)
	path := fmt.Sprintf("%s/%d", api, record.ID)
	remove := path + "?revision=1"
	b.send("DELETE", path+"?revision=8", nil, 409, nil)
	list := func(kind string, total int) p.RecycleList {
		t.Helper()
		var l p.RecycleList
		b.send("GET", "/v1/recycle?kind="+kind, nil, 200, &l)
		if l.Total != total || len(l.Items) != total {
			t.Fatalf("分类 %s: %d, want %d", kind, l.Total, total)
		}
		return l
	}
	list("", 0)
	b.send("DELETE", remove, nil, 200, nil)
	b.send("GET", path, nil, 404, nil)
	b.send("DELETE", remove, nil, 404, nil)
	var page struct{ Total int }
	b.send("GET", api, nil, 200, &page)
	if page.Total != 0 {
		t.Fatal("回收中的记录出现在列表")
	}
	item := list("record", 1).Items[0]
	op := "/v1/recycle/record/" + item.ID
	change := p.RecycleChange{Revision: item.Revision}
	u.send("POST", op+"/restore", change, 403, nil)
	b.send("POST", op+"/purge", change, 400, nil)
	b.send("POST", op+"/restore", change, 200, nil)
	b.send("POST", op+"/restore", change, 404, nil)
	var after struct {
		ID, Revision int64
		Title        string
	}
	b.send("GET", path, nil, 200, &after)
	if after.ID != record.ID || after.Revision != 2 || after.Title != "测试商品" {
		t.Fatalf("恢复丢失原信息: %+v", after)
	}
	b.send("DELETE", remove, nil, 409, nil)
	b.send("DELETE", path+"?revision=2", nil, 200, nil)
	item = list("record", 1).Items[0]
	b.send("POST", "/v1/recycle/record/"+item.ID+"/purge", p.RecycleChange{Revision: item.Revision, Confirm: item.ID}, 200, nil)
	var count int
	if err := app.db.QueryRow("SELECT COUNT(*) FROM gen_products").Scan(&count); err != nil || count != 0 {
		t.Fatal("未清除回收记录", err)
	}
	var a p.Article
	b.send("POST", "/v1/articles", p.ArticleChange{Title: "草稿", Category: "指南", Body: "保留历史", Action: "draft"}, 200, &a)
	article := "/v1/articles/" + a.ID
	trash := "/v1/recycle/articles/" + a.ID
	b.send("PUT", article+"/publish", p.ArticlePublication{Revision: 1, Action: "publish"}, 200, nil)
	b.send("POST", trash, p.Revision{Revision: 2}, 409, nil)
	b.send("PUT", article+"/publish", p.ArticlePublication{Revision: 2, Action: "withdraw"}, 200, nil)
	b.send("POST", trash, p.Revision{Revision: 3}, 200, nil)
	b.send("GET", article+"?editorial=true", nil, 404, nil)
	b.send("GET", article+"/history", nil, 404, nil)
	var file p.File
	b.send("POST", "/v1/files", p.Upload{Name: "example.txt", Data: []byte("recycle")}, 200, &file)
	pathFile := "/v1/recycle/file/" + file.ID
	b.send("POST", pathFile+"/purge", p.RecycleChange{Revision: 1, Confirm: file.ID}, 409, nil)
	b.send("POST", "/v1/oxs/media/change", p.OxsChange{Action: "trash", Items: []p.OxsEdit{{ID: file.ID, Revision: 1}}}, 200, nil)
	list("", 2)
	item = list("article", 1).Items[0]
	must(app.db.Exec("UPDATE kit_articles SET author=? WHERE id=?", author.User.ID, a.ID))
	must(app.db.Exec("UPDATE users SET disabled=1 WHERE id=?", author.User.ID))
	b.send("POST", "/v1/recycle/article/"+item.ID+"/restore", p.RecycleChange{Revision: item.Revision}, 200, nil)
	b.send("GET", article+"?editorial=true", nil, 200, &a)
	if a.Author != admin.User.ID || a.Revision != 4 || a.State != "draft" || a.Published != 0 || a.Body != "保留历史" {
		t.Fatal("文章恢复异常")
	}
	b.send("GET", article, nil, 404, nil)
	item = list("file", 1).Items[0]
	b.send("POST", pathFile+"/restore", p.RecycleChange{Revision: item.Revision}, 200, nil)
	list("", 0)
	b.send("POST", trash, p.Revision{Revision: 4}, 200, nil)
	item = list("article", 1).Items[0]
	b.send("POST", "/v1/recycle/article/"+item.ID+"/purge", p.RecycleChange{Revision: item.Revision, Confirm: item.ID}, 200, nil)
	list("", 0)
	if err := app.db.QueryRow("SELECT COUNT(*) FROM kit_article_versions").Scan(&count); err != nil || count != 0 {
		t.Fatal("文章版本未清除", err)
	}
}
