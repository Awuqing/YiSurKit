package platform

import (
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"testing"
)

func TestWorkspace(t *testing.T) {
	opts := systemTestOptions(t, "YISURKIT_WORK_TEST")
	f := start(t, func(cfg *Config) {
		if opts.Driver != "" {
			cfg.Database = ""
			cfg.DatabaseOptions = opts
			cfg.RequireEmptyDatabase = true
		}
	})
	a := f.admin
	owner, _ := f.login("19900000044")
	peer, _ := f.login("19900000045")
	uid := must(owner.Session(ctx)).User.ID
	must(a.ChangeRole(ctx, "authors", p.RoleChange{Name: "投稿人", Scope: "self", Permissions: []string{"articles.edit"}}))
	must(a.GrantRole(ctx, p.RoleGrant{Subject: "user", SubjectID: uid, Role: "authors", Reason: "投稿"}))
	v := p.ArticleChange{Title: "服务公告", Category: "公告", Body: "原文", Action: "submit"}
	article := must(owner.SaveArticle(ctx, v))
	_, err := peer.Article(ctx, article.ID, p.ArticleRead{})
	wantCode(t, err, "not_found")
	v.ID, v.Revision, v.Action = article.ID, article.Revision, "publish"
	_, err = owner.PublishArticle(ctx, article.ID, p.ArticlePublication{Action: v.Action, Revision: v.Revision})
	wantCode(t, err, "forbidden")
	v.Starts = f.clock.Load() + 5
	v.Ends = f.clock.Load() + 20
	revised := must(a.PublishArticle(ctx, v.ID, p.ArticlePublication{Action: v.Action, Revision: v.Revision, Starts: v.Starts, Ends: v.Ends}))
	if revised.State != "scheduled" || must(peer.Articles(ctx, p.ArticleQuery{})).Total != 0 {
		t.Fatal("定时发布提前可见")
	}
	f.clock.Add(6)
	if must(peer.Articles(ctx, p.ArticleQuery{Keyword: "服务"})).Total != 1 {
		t.Fatal("未按时发布")
	}
	v.Action = "draft"
	v.Body = "新草稿"
	v.Revision = revised.Revision
	draft := must(owner.SaveArticle(ctx, v))
	if must(peer.Article(ctx, v.ID, p.ArticleRead{})).Body != "原文" || draft.Body != "新草稿" {
		t.Fatal("草稿影响已发布内容")
	}
	_, err = peer.ArticleHistory(ctx, v.ID, p.Page{})
	wantCode(t, err, "forbidden")
	if must(a.ArticleHistory(ctx, v.ID, p.Page{})).Total != 3 {
		t.Fatal("未记录版本")
	}
	restore := must(owner.RestoreArticle(ctx, v.ID, p.ArticleRestore{Revision: draft.Revision, Version: 1}))
	if restore.Body != "原文" || restore.State != "draft" {
		t.Fatal("恢复版本未新建草稿")
	}
	_, err = owner.SaveArticle(ctx, v)
	wantCode(t, err, "revision_conflict")
	f.clock.Add(15)
	_, err = peer.Article(ctx, v.ID, p.ArticleRead{})
	wantCode(t, err, "not_found")
	file := must(owner.Upload(ctx, p.Upload{Name: "detail.txt", Data: []byte("sample")}))
	issue := p.OpenTicket{Subject: "申请帮助", Body: "测试", Category: "咨询", FileID: file.ID, Priority: 1}
	_, err = peer.OpenTicket(ctx, issue)
	wantCode(t, err, "not_found")
	ticket := must(owner.OpenTicket(ctx, issue))
	if must(a.Tickets(ctx, p.TicketQuery{View: "unassigned"})).Total != 1 || must(peer.Tickets(ctx, p.TicketQuery{})).Total != 0 {
		t.Fatal("工单可见性错误")
	}
	_, err = peer.TicketDetail(ctx, ticket.ID)
	wantCode(t, err, "not_found")
	_, err = peer.DownloadTicketFile(ctx, ticket.ID, file.ID)
	wantCode(t, err, "not_found")
	_, err = owner.Tickets(ctx, p.TicketQuery{View: "all"})
	wantCode(t, err, "forbidden")
	_, err = owner.UpdateTicket(ctx, ticket.ID, p.TicketAction{Revision: 1, Action: "resolve", Body: "自助处理"})
	wantCode(t, err, "forbidden")
	_, err = a.UpdateTicket(ctx, ticket.ID, p.TicketAction{Revision: 1, Action: "assign", Agent: uid})
	wantCode(t, err, "assignee_forbidden")
	if string(must(a.DownloadTicketFile(ctx, ticket.ID, file.ID)).Data) != "sample" {
		t.Fatal("附件不可用")
	}
	unrelated := must(owner.Upload(ctx, p.Upload{Name: "private.txt", Data: []byte("private")}))
	_, err = a.DownloadTicketFile(ctx, ticket.ID, unrelated.ID)
	wantCode(t, err, "not_found")
	_, err = owner.DeleteFile(ctx, file.ID)
	wantCode(t, err, "file_referenced")
	if string(must(a.DownloadTicketFile(ctx, ticket.ID, file.ID)).Data) != "sample" {
		t.Fatal("拒绝删除后工单附件应保持可用")
	}
	must(owner.DeleteFile(ctx, unrelated.ID))
	_, err = owner.Download(ctx, unrelated.ID)
	wantCode(t, err, "not_found")
	must(a.UpdateTicket(ctx, ticket.ID, p.TicketAction{Revision: 1, Action: "claim", Due: f.clock.Load() + 30}))
	_, err = a.UpdateTicket(ctx, ticket.ID, p.TicketAction{Revision: 1, Action: "claim"})
	wantCode(t, err, "revision_conflict")
	f.clock.Add(31)
	if must(a.Tickets(ctx, p.TicketQuery{View: "overdue"})).Total != 1 {
		t.Fatal("逾期工单统计错误")
	}
	must(a.UpdateTicket(ctx, ticket.ID, p.TicketAction{Revision: 2, Action: "wait", Body: "请补充说明"}))
	must(owner.UpdateTicket(ctx, ticket.ID, p.TicketAction{Revision: 3, Action: "reply", Body: "已补充"}))
	must(a.UpdateTicket(ctx, ticket.ID, p.TicketAction{Revision: 4, Action: "resolve", Body: "已处理"}))
	must(owner.UpdateTicket(ctx, ticket.ID, p.TicketAction{Revision: 5, Action: "close"}))
	_, err = a.UpdateTicket(ctx, ticket.ID, p.TicketAction{Revision: 6, Action: "reply", Body: "已关闭"})
	wantCode(t, err, "revision_conflict")
	must(owner.UpdateTicket(ctx, ticket.ID, p.TicketAction{Revision: 6, Action: "reopen"}))
	if len(must(owner.TicketDetail(ctx, ticket.ID)).History) != 7 {
		t.Fatal("工单记录错误")
	}
}
