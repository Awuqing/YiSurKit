package platform

import (
	"strings"
	"testing"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func TestBusinessRetention(t *testing.T) {
	opts := systemTestOptions(t, "YISURKIT_RETENTION_TEST")
	f := start(t, func(cfg *Config) {
		cfg.Modules = []string{"articles", "tickets", "recycle"}
		if opts.Driver != "" {
			cfg.Database = ""
			cfg.DatabaseOptions = opts
			cfg.RequireEmptyDatabase = true
		}
	})
	a := f.admin
	rules := must(a.RetentionRules(ctx))
	if len(rules.Items) != 2 || rules.Items[0].Automatic || rules.Items[0].AgeDays != 90 {
		t.Fatal(rules)
	}
	now := f.clock.Load()
	user, _ := f.login("19900011364")
	ticket := must(user.OpenTicket(ctx, p.OpenTicket{Subject: "核对资料", Body: "客户问题", Category: "咨询", Priority: 1}))
	closed := must(a.UpdateTicket(ctx, ticket.ID, p.TicketAction{Action: "close", Revision: ticket.Revision}))
	in := p.ArchiveRange{Kind: "ticket", From: now, Until: now + 1}
	if v := must(a.PreviewArchive(ctx, in)); len(v.Items) > 0 {
		t.Fatal("默认不应归档新工单")
	}
	_, err := user.SetRetention(ctx, "ticket", p.RetentionRule{Kind: "ticket"})
	wantCode(t, err, "forbidden")
	rule := must(a.SetRetention(ctx, "ticket", p.RetentionRule{Kind: "ticket", KeepDays: 2}))
	if v := must(a.PreviewArchive(ctx, p.ArchiveRange{Kind: "ticket", Until: now})); len(v.Items) != 0 {
		t.Fatal("时间上界应排除")
	}
	pv := must(a.PreviewArchive(ctx, in))
	if len(pv.Items) != 1 || pv.Items[0].Title != "核对资料" || pv.Proof == "" {
		t.Fatal(pv)
	}
	selection := p.ArchiveSelection{ArchiveRange: in, Proof: pv.Proof}
	open := must(a.UpdateTicket(ctx, closed.ID, p.TicketAction{Action: "reopen", Revision: closed.Revision}))
	_, err = a.ArchiveRecords(ctx, selection)
	wantCode(t, err, "archive_changed")
	closed = must(a.UpdateTicket(ctx, open.ID, p.TicketAction{Action: "close", Revision: open.Revision}))
	selection.Proof = must(a.PreviewArchive(ctx, in)).Proof
	if v := must(a.ArchiveRecords(ctx, selection)); v.Count != 1 {
		t.Fatal(v)
	}
	_, err = a.ArchiveRecords(ctx, selection)
	wantCode(t, err, "archive_changed")
	record := must(a.BusinessArchives(ctx, p.BusinessArchiveQuery{Kind: "ticket", ObjectID: ticket.ID})).Items[0]
	_, err = user.ViewArchive(ctx, record.ID)
	wantCode(t, err, "forbidden")
	if record.Title != "核对资料" {
		t.Fatal("缺少归档标题")
	}
	raw := must(a.ViewArchive(ctx, record.ID))
	if raw.State != "closed" || int64(len(raw.Entries)) != closed.Revision || raw.Entries[0].Text != "客户问题" || record.Expires != now+2*86400 {
		t.Fatal("归档内容或保留期错误")
	}
	var stored string
	if e := f.app.db.QueryRow("SELECT body FROM kit_record_parts WHERE archive_id=? AND part_no=0", record.ID).Scan(&stored); e != nil || stored == "" || strings.Contains(stored, "客户问题") {
		t.Fatal("存储内容应为密文", e)
	}
	rule.KeepDays = 30
	must(a.SetRetention(ctx, "ticket", rule.RetentionRule))
	if rec := must(a.ViewArchive(ctx, record.ID)); rec.Record.Expires != record.Expires {
		t.Fatal("不能追溯修改已存档内容的保留期")
	}
	// 多段归档在源记录被回收后仍可核验。无保留期限的副本不进入清理队列。
	article := must(a.SaveArticle(ctx, p.ArticleChange{Title: "部署说明", Body: strings.Repeat("资料", 6200), Category: "文档", Action: "submit"}))
	article = must(a.PublishArticle(ctx, article.ID, p.ArticlePublication{Action: "publish", Revision: article.Revision}))
	must(a.SetRetention(ctx, "article", p.RetentionRule{Kind: "article", Automatic: true}))
	retentionWorker(ctx, f.app)
	if must(a.BusinessArchives(ctx, p.BusinessArchiveQuery{Kind: "article"})).Total != 0 {
		t.Fatal("在用文章不能提前归档")
	}
	article = must(a.PublishArticle(ctx, article.ID, p.ArticlePublication{Action: "withdraw", Revision: article.Revision}))
	f.clock.Add(3601)
	retentionWorker(ctx, f.app)
	pages := must(a.BusinessArchives(ctx, p.BusinessArchiveQuery{Kind: "article"}))
	if pages.Total != 1 {
		t.Fatal("自动归档失败", must(a.RetentionRules(ctx)))
	}
	archived := pages.Items[0]
	must(a.RecycleArticle(ctx, article.ID, p.Revision{Revision: article.Revision}))
	content := must(a.ViewArchive(ctx, archived.ID))
	if len(content.Entries) != 3 || content.Entries[0].Text != article.Body {
		t.Fatal("缺少文章版本")
	}
	if _, err = f.app.db.Exec("UPDATE kit_record_parts SET body='invalid' WHERE archive_id=? AND part_no=1", archived.ID); err != nil {
		t.Fatal(err)
	}
	_, err = a.ViewArchive(ctx, archived.ID)
	wantCode(t, err, "archive_invalid")
	f.clock.Store(record.Expires)
	retentionWorker(ctx, f.app)
	var count int
	if e := f.app.db.QueryRow("SELECT COUNT(*) FROM kit_record_parts WHERE archive_id=?", record.ID).Scan(&count); e != nil || count != 0 {
		t.Fatal("没有按期清理副本", e)
	}
	a, _ = f.login(owner)
	if target := must(a.TicketDetail(ctx, ticket.ID)); target.Ticket.State != "closed" {
		t.Fatal("源工单不应被移除")
	}
	_, err = a.ViewArchive(ctx, record.ID)
	wantCode(t, err, "not_found")
	if v := must(a.PreviewArchive(ctx, in)); len(v.Items) != 0 {
		t.Fatal("到期版本不应被再次归档")
	}
}
