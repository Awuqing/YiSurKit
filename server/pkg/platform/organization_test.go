package platform

import (
	"slices"
	"testing"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/sdk"
)

func TestOrganizationGrants(t *testing.T) {
	opts := systemTestOptions(t, "YISURKIT_ORG_TEST")
	f := start(t, func(cfg *Config) {
		if opts.Driver != "" {
			cfg.Database = ""
			cfg.DatabaseOptions = opts
			cfg.RequireEmptyDatabase = true
		}
	})
	a := f.admin
	for _, u := range []string{"design", "service"} {
		must(a.SaveUnit(ctx, u, p.Unit{Key: u, Name: u, Enabled: true, Parent: "root"}))
	}
	must(a.ChangeRole(ctx, "readers", p.RoleChange{Name: "客户经理", Scope: "all", Permissions: []string{"users.read"}}))
	must(a.ChangeRole(ctx, "reviewers", p.RoleChange{Name: "复核员", Scope: "unit"}))
	must(a.SaveFieldRules(ctx, "readers", p.FieldRules{Items: []p.FieldRule{{Field: "email", Mode: "hidden"}, {Field: "name", Mode: "masked", Editable: false}}}))
	copy := must(a.CopyRole(ctx, "readers", p.CopyRole{Key: "trainees", Name: "实习经理"}))
	if len(must(a.FieldRules(ctx, copy.Key)).Items) != 2 {
		t.Fatal("复制角色遗漏字段权限")
	}
	uid := must(a.CreateUser(ctx, p.NewUser{Name: "测试岗位", Phone: "19900000092", Unit: "design", Role: "user"}, sdk.NewKey())).ID
	peer := must(a.CreateUser(ctx, p.NewUser{Name: "客服同事", Phone: "19900000093", Email: "sample@example.invalid", Unit: "service", Role: "user"}, sdk.NewKey()))
	client, _ := f.login("19900000092")
	other, _ := f.login("19900000093")
	file := must(other.Upload(ctx, p.Upload{Name: "memo.txt", Data: []byte("peer")}))
	team := must(a.SaveOrgTeam(ctx, "helpdesk", p.OrgTeam{Key: "helpdesk", Kind: "post", Name: "服务岗", Unit: "design", Members: []string{uid, uid}, Enabled: true}))
	if len(team.Members) != 1 || len(must(a.OrgTeams(ctx)).Items) != 1 {
		t.Fatal("成员去重失败")
	}
	inherited := must(a.GrantRole(ctx, p.RoleGrant{Subject: "role", SubjectID: "reviewers", Role: "readers", Reason: "继承查询权限"}))
	_, err := a.GrantRole(ctx, p.RoleGrant{Subject: "role", SubjectID: "readers", Role: "reviewers", Reason: "错误继承"})
	wantCode(t, err, "role_cycle")
	g := must(a.GrantRole(ctx, p.RoleGrant{Subject: "team", SubjectID: team.Key, Role: "reviewers", Reason: "临时代理", Units: []string{"service"}, Starts: f.clock.Load() + 10, Ends: f.clock.Load() + 20}))
	_, err = client.Users(ctx, p.UsersQuery{})
	wantCode(t, err, "forbidden")
	f.clock.Add(11)
	users := must(client.Users(ctx, p.UsersQuery{}))
	if users.Total != 1 || users.Items[0].ID != peer.ID || users.Items[0].Email != "" || users.Items[0].Name != "客***" {
		t.Fatalf("按动作合并数据范围或字段限制失败 %v", users.Total)
	}
	if got := must(client.Users(ctx, p.UsersQuery{Keyword: "客服同事"})); got.Total != 0 {
		t.Fatal("不能通过搜索匹配已脱敏的姓名")
	}
	if got := must(client.Users(ctx, p.UsersQuery{Keyword: peer.ID})); got.Total != 1 {
		t.Fatal("精确编号查询异常")
	}
	_, err = client.Download(ctx, file.ID)
	wantCode(t, err, "not_found")
	report := must(a.AccessPreview(ctx, uid))
	if len(report.Grants) != 2 || !slices.Contains(report.Role.Permissions, "users.read") {
		t.Fatal("未显示继承来源")
	}
	_, err = client.Profile(ctx, p.Profile{Name: "自行更名", Revision: report.User.Revision})
	wantCode(t, err, "forbidden")
	f.clock.Add(10)
	_, err = client.Users(ctx, p.UsersQuery{})
	wantCode(t, err, "forbidden")
	must(a.WithdrawGrant(ctx, g.ID))
	must(a.WithdrawGrant(ctx, inherited.ID))
	must(a.DeleteOrgTeam(ctx, team.Key, p.Revision{Revision: team.Revision}))
	if len(must(a.OrgTeams(ctx)).Items) != 0 {
		t.Fatal("岗位未移除")
	}
}
