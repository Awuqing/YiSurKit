package platform

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/sdk"
)

func TestUserAndAuditQueryFilters(t *testing.T) {
	f := start(t)
	first := f.clock.Add(10)
	person := must(f.admin.CreateUser(ctx, p.NewUser{Name: "项目成员", Phone: "19900000002", Role: "user", Unit: "root"}, sdk.NewKey()))
	end := f.clock.Add(10)
	other := must(f.admin.CreateUser(ctx, p.NewUser{Name: "其他成员", Phone: "19900000003", Role: "user", Unit: "root"}, sdk.NewKey()))
	if person.CreatedAt != first || f.session.User.CreatedAt >= first || f.session.User.CreatedAt == 0 {
		t.Fatal("用户信息未保留创建时间")
	}
	if person.UnitName != "总部" || person.RoleName != "普通用户" {
		t.Fatal("用户列表应提供可读的角色和部门")
	}
	if match := must(f.admin.Users(ctx, p.UsersQuery{Keyword: "项目"})); match.Total != 1 || match.Items[0].ID != person.ID {
		t.Fatal("名称查询失败")
	}
	if all := must(f.admin.Users(ctx, p.UsersQuery{Keyword: "%"})); all.Total != 0 {
		t.Fatal("查询词应按字面匹配")
	}
	window := p.UsersQuery{CreatedFrom: first, CreatedTo: end, Limit: 1}
	got := must(f.admin.Users(ctx, window))
	if got.Total != 1 || len(got.Items) != 1 || got.Items[0].ID != person.ID || got.Items[0].CreatedAt != first {
		t.Fatal("账号查询未按创建时间左闭右开过滤")
	}
	window.UserID = other.ID
	if got = must(f.admin.Users(ctx, window)); got.Total != 0 {
		t.Fatal("账号编号与时间过滤没有同时生效")
	}
	if got = must(f.admin.Users(ctx, p.UsersQuery{UserID: f.session.User.ID})); got.Total != 1 || !got.Items[0].Owner || got.Items[0].Role != "admin" {
		t.Fatal("账号查询未识别初始管理员")
	}
	filter := p.AuditQuery{ActorID: f.session.User.ID, CreatedFrom: first, CreatedTo: end}
	logs := must(f.admin.Audit(ctx, filter))
	if logs.Total != 1 || len(logs.Items) != 1 || logs.Items[0].Target != person.ID || logs.Items[0].TargetName != person.Name || logs.Items[0].Result != "success" || logs.Items[0].CreatedAt != first || logs.Items[0].RequestID == "" {
		t.Fatal("操作审计缺少目标、请求、结果或时间")
	}
	filter.Actor = f.session.User.Name
	if byName := must(f.admin.Audit(ctx, filter)); filter.Actor == "" || byName.Total != 1 || byName.Items[0].ActorName != filter.Actor {
		t.Fatal("应支持按操作人姓名查询，并展示用户当前名称")
	}
	filter.Actor = "%"
	if must(f.admin.Audit(ctx, filter)).Total != 0 {
		t.Fatal("操作人姓名按字面匹配")
	}
	filter = p.AuditQuery{RequestID: logs.Items[0].RequestID}
	if logs = must(f.admin.Audit(ctx, filter)); logs.Total != 1 || logs.Items[0].Target != person.ID {
		t.Fatal("请求编号过滤错误")
	}
	filter.ActorID = person.ID
	if must(f.admin.Audit(ctx, filter)).Total != 0 {
		t.Fatal("请求编号不能绕过操作人条件")
	}
	_, err := f.admin.Users(ctx, p.UsersQuery{CreatedFrom: first, CreatedTo: first})
	wantCode(t, err, "invalid_input")
	_, err = f.admin.Audit(ctx, p.AuditQuery{CreatedFrom: end, CreatedTo: first})
	wantCode(t, err, "invalid_input")
}

func TestAuditorWithoutUserLookup(t *testing.T) {
	f := start(t)
	role := must(f.admin.ChangeRole(ctx, "auditor", p.RoleChange{Name: "日志专员", Scope: "all", Permissions: []string{"audit.read"}}))
	must(f.admin.CreateUser(ctx, p.NewUser{Name: "审核员", Phone: "19900000181", Role: role.Key}, sdk.NewKey()))
	viewer, _ := f.login("19900000181")
	logs := must(viewer.Audit(ctx, p.AuditQuery{Actor: f.session.User.ID}))
	if logs.Total == 0 || logs.Items[0].ActorName != "" {
		t.Fatal("只允许查看日志时应保留原始编号并省略姓名")
	}
	for _, row := range logs.Items {
		if row.TargetName != "" || row.ActorName != "" {
			t.Fatal("未授予查看用户或角色权限时不应显示名称")
		}
	}
	if must(viewer.Audit(ctx, p.AuditQuery{Actor: f.session.User.Name})).Total != 0 {
		t.Fatal("只允许查看日志时不提供姓名查询")
	}
}

func TestGetQuerySourcesAndBounds(t *testing.T) {
	read := func(q, body string) (p.UsersQuery, error) {
		req := httptest.NewRequest(http.MethodGet, "http://localhost/v1/users?"+q, strings.NewReader(body))
		if body != "" {
			req.ContentLength = -1
		}
		c := &request{r: req, op: Operation{Method: req.Method, Input: reflect.TypeFor[p.UsersQuery]()}}
		var got p.UsersQuery
		err := c.read(&got)
		return got, err
	}
	if got, err := read("userId=demo&createdFrom=123", ""); err != nil || got.UserID != "demo" || got.Limit != 50 || got.Offset != 0 || got.CreatedFrom != 123 {
		t.Fatalf("查询参数或默认值错误 %v", err)
	}
	for _, q := range []string{"actorId=wrong", "userId=a&userId=b", "offset=-1", "limit=0", "limit=201", "createdFrom=-1", "createdTo=abc", "userId=" + strings.Repeat("a", 65)} {
		if _, err := read(q, ""); err == nil {
			t.Errorf("错误接受查询 %s", q)
		}
	}
	if _, err := read("", "{}"); err == nil {
		t.Error("GET 不应接受分段正文")
	}
}
