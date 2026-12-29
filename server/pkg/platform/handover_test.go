package platform

import (
	"slices"
	"testing"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/sdk"
)

func TestHandover(t *testing.T) {
	opts := systemTestOptions(t, "YISURKIT_HANDOVER_TEST")
	f := start(t, func(cfg *Config) {
		if opts.Driver != "" {
			cfg.Database = ""
			cfg.DatabaseOptions = opts
			cfg.RequireEmptyDatabase = true
		}
	})
	a := f.admin
	role := must(a.ChangeRole(ctx, "editor", p.RoleChange{Name: "内容客服", Scope: "all", Permissions: []string{"tickets.manage", "articles.edit", "designer.build"}}))
	create := func(phone, name string) p.User {
		return must(a.CreateUser(ctx, p.NewUser{Name: name, Role: role.Key, Phone: phone, Unit: "root"}, sdk.NewKey()))
	}
	source, target := create("19900000071", "交接人"), create("19900000072", "接收人")
	from, _ := f.login("19900000071")
	to, _ := f.login("19900000072")
	guest, customer := f.login("19900000073")
	pair := p.HandoverPair{Source: source.ID, Target: target.ID}
	_, err := from.HandoverPreview(ctx, pair)
	wantCode(t, err, "forbidden")
	_, err = a.HandoverPreview(ctx, p.HandoverPair{Source: f.session.User.ID, Target: target.ID})
	wantCode(t, err, "invalid_pair")
	article := must(from.SaveArticle(ctx, p.ArticleChange{Title: "示例公告", Category: "指南", Body: "发布正文", Action: "submit"}))
	live := must(a.PublishArticle(ctx, article.ID, p.ArticlePublication{Revision: article.Revision, Action: "publish"}))
	doc := p.DesignerDocument{Key: "support_form", Kind: "form", Title: "咨询", Scope: "role", Viewers: []string{"*"}, Submitters: []string{"user"}, Fields: []p.DesignerField{{Key: "purpose", Label: "用途", Kind: "text", Limit: 30}}}
	saved := must(from.DesignerSave(ctx, doc.Key, p.DesignerSave{Document: doc}))
	ticket := must(guest.OpenTicket(ctx, p.OpenTicket{Subject: "测试", Category: "咨询", Body: "答复", Priority: 1}))
	ticket = must(from.UpdateTicket(ctx, ticket.ID, p.TicketAction{Action: "claim", Revision: ticket.Revision}))
	position := must(a.SaveOrgTeam(ctx, "service", p.OrgTeam{Key: "service", Kind: "group", Name: "值班", Leader: source.ID, Enabled: true}))
	blocks := must(a.HandoverPreview(ctx, p.HandoverPair{Source: source.ID, Target: customer.User.ID}))
	if len(blocks.Groups) != 4 || slices.ContainsFunc(blocks.Groups, func(v p.HandoverGroup) bool { return v.Blocked == "" }) {
		t.Fatal("没有拦截无权接收的工作", blocks.Groups)
	}
	position.Members = append(position.Members, target.ID)
	must(a.SaveOrgTeam(ctx, "service", position))
	preview := must(a.HandoverPreview(ctx, pair))
	move := p.HandoverInput{Source: source.ID, Target: target.ID, Stamp: preview.Stamp, Reason: "新岗位轮换", Kinds: []string{"tickets", "articles", "documents", "leaders"}, Disable: true}
	ticket = must(from.UpdateTicket(ctx, ticket.ID, p.TicketAction{Action: "wait", Revision: ticket.Revision, Body: "等待补充"}))
	_, err = a.Handover(ctx, move)
	wantCode(t, err, "handover_changed")
	if v := must(from.Article(ctx, article.ID, p.ArticleRead{Editorial: true})); v.Revision != live.Revision {
		t.Fatal("旧预览仍写入")
	}
	move.Stamp = must(a.HandoverPreview(ctx, pair)).Stamp
	subset := move
	subset.Kinds = []string{"tickets"}
	_, err = a.Handover(ctx, subset)
	wantCode(t, err, "handover_remaining")
	log := must(a.Handover(ctx, move))
	if len(log.Groups) != 4 || !log.Disabled || must(a.Handovers(ctx, p.Page{})).Total != 1 {
		t.Fatal(log)
	}
	_, err = from.Session(ctx)
	wantCode(t, err, "unauthorized")
	if v := must(guest.Articles(ctx, p.ArticleQuery{})); v.Total != 1 || v.Items[0].Author != source.ID {
		t.Fatal("署名或列表错误", v)
	}
	if v := must(guest.Article(ctx, article.ID, p.ArticleRead{})); v.Author != source.ID || v.Revision != live.Revision || v.Body != "发布正文" {
		t.Fatal("交接改动了读者页面", v)
	}
	if v := must(to.Article(ctx, article.ID, p.ArticleRead{Editorial: true})); v.Author != target.ID || v.Revision != live.Revision+1 {
		t.Fatal("交接后无法编辑", v)
	}
	if v := must(to.DesignerGet(ctx, doc.Key, p.DesignerQuery{Draft: true})); v.Revision != saved.Revision+1 {
		t.Fatal("表单归属没有更新")
	}
	if v := must(guest.TicketDetail(ctx, ticket.ID)); v.Ticket.Owner != customer.User.ID || v.Ticket.Agent != target.ID || v.Ticket.State != ticket.State || v.History[len(v.History)-1].Action != "handover" {
		t.Fatal("工单移交异常", v)
	}
	if v := must(a.OrgTeams(ctx)).Items[0]; v.Leader != target.ID || len(v.Members) != 2 {
		t.Fatal("组成员变化", v)
	}
	_, err = a.Handover(ctx, move)
	if err == nil {
		t.Fatal("重复预览再次生效")
	}
}

func TestHandoverBatches(t *testing.T) {
	f := start(t, func(cfg *Config) { cfg.Modules = []string{"organization", "articles"} })
	a := f.admin
	_, source := f.login("19900000088")
	for i := 0; i <= handoverSize; i++ {
		id := sdk.NewKey()
		if _, err := f.app.db.ExecContext(ctx, "INSERT INTO kit_articles VALUES(?,?,1,0,0,0,0,'draft',?)", id, source.User.ID, f.clock.Load()); err != nil {
			t.Fatal(err)
		}
		if _, err := f.app.db.ExecContext(ctx, "INSERT INTO kit_article_versions VALUES(?,1,'draft',?,'示例','分类','','正文',?)", id, source.User.ID, f.clock.Load()); err != nil {
			t.Fatal(err)
		}
	}
	pair := p.HandoverPair{Source: source.User.ID, Target: f.session.User.ID}
	for i, want := range []int{handoverSize, 1} {
		plan := must(a.HandoverPreview(ctx, pair))
		if len(plan.Groups) != 1 || plan.Groups[0].Count != want || plan.Groups[0].More != (i == 0) {
			t.Fatal(plan)
		}
		move := p.HandoverInput{Source: pair.Source, Target: pair.Target, Reason: "分批交接", Stamp: plan.Stamp, Kinds: []string{"articles"}}
		must(a.Handover(ctx, move))
	}
	if len(must(a.HandoverPreview(ctx, pair)).Groups) != 0 {
		t.Fatal("未完成分批交接")
	}
}
