package platform

import (
	"database/sql"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func TestWorkflowBrowser(t *testing.T) {
	testFeatureBrowser(t, "YISURKIT_WORKFLOW_TEST_WEB", "workflow", "workflow", "messages")
}

func TestWorkflowDatabase(t *testing.T) {
	now := time.Date(2031, 7, 8, 13, 0, 0, 0, time.UTC)
	cfg := newConfig(t)
	cfg.Modules = []string{"workflow", "organization", "jobs", "messages"}
	cfg.Clock = func() time.Time { return now }
	if driver, dsn := os.Getenv("YISURKIT_WORKFLOW_TEST_DRIVER"), os.Getenv("YISURKIT_WORKFLOW_TEST_DSN"); driver != "" || dsn != "" {
		if driver != "mysql" && driver != "postgres" || dsn == "" {
			t.Fatal("请指定专属隔离空库")
		}
		cfg.Database = ""
		cfg.DatabaseOptions = storage.Options{Driver: storage.Dialect(driver), DSN: dsn}
		cfg.RequireEmptyDatabase = true
	}
	app := must(Open(ctx, cfg))
	defer app.Close()
	login := func(phone string) (*federationBrowser, p.User) {
		f := &federationBrowser{t: t, app: app}
		return f, f.sms(phone, "", 200).User
	}
	admin, ownerUser := login(owner)
	author, applicant := login("13811119131")
	a, first := login("13811119132")
	b, second := login("13811119133")
	d, third := login("13811119134")
	viewer, cc := login("13811119135")
	settings := p.WorkflowDesign{Key: "expense", Name: "支出审批", Published: true, StarterRoles: []string{"user"}, JobMethod: "system_summary", JobArguments: `{"files":true}`,
		Steps: []p.WorkflowStep{
			{Key: "route", Name: "金额分支", Mode: "branch", Condition: "amount_ge", Threshold: 10000, Match: "both", Next: "either"},
			{Key: "both", Name: "双人会签", Mode: "all", Assignee: "user", Targets: []string{first.ID, second.ID}, Next: "sequence"},
			{Key: "sequence", Name: "顺签", Mode: "sequence", Assignee: "user", Targets: []string{first.ID, second.ID}, Next: "final"},
			{Key: "either", Name: "双人或签", Mode: "any", Assignee: "user", Targets: []string{first.ID, second.ID}, Next: "final"},
			{Key: "final", Name: "管理员审批", Mode: "any", Assignee: "role", Targets: []string{"admin"}},
		}}
	author.send("POST", "/v1/workflows", settings, 403, nil)
	author.send("GET", "/v1/workflows?history=true", nil, 403, nil)
	settings.Steps[1].Next = "route"
	admin.send("POST", "/v1/workflows", settings, 400, nil)
	settings.Steps[1].Next = "sequence"
	var design p.WorkflowDesign
	admin.send("POST", "/v1/workflows", settings, 200, &design)
	admin.send("POST", "/v1/workflows", settings, 409, nil)
	var list p.WorkflowDesigns
	author.send("GET", "/v1/workflows", nil, 200, &list)
	if list.Total != 1 || list.Items[0].JobArguments != "" || len(list.Items[0].Steps) > 0 {
		t.Fatal("发起人不应收到内部任务配置与人员清单")
	}

	in := p.WorkflowStart{EventID: identity.ID(), Title: "采购申请", Amount: 10000, Category: "设备", Notes: "测试申请", Key: design.Key, Version: design.Version}
	var v, duplicate p.WorkflowCase
	admin.send("POST", "/v1/workflow/cases", in, 403, nil)
	author.send("POST", "/v1/workflow/cases", in, 200, &v)
	author.send("POST", "/v1/workflow/cases", in, 200, &duplicate)
	if v.ID != duplicate.ID || v.Step != "both" || v.Revision != 1 {
		t.Fatal("幂等提交或条件路由错误")
	}
	in.Amount = 300
	author.send("POST", "/v1/workflow/cases", in, 409, nil)
	path := func() string { return "/v1/workflow/cases/" + v.ID }
	action := func(who *federationBrowser, op, to string, expected int) {
		t.Helper()
		data := p.WorkflowAction{Revision: v.Revision, Action: op, UserID: to, Comment: "已核实"}
		if expected == 200 {
			who.send("POST", path(), data, expected, &v)
		} else {
			who.send("POST", path(), data, expected, nil)
		}
	}
	count := func(who *federationBrowser, box string, expected int) {
		t.Helper()
		var result p.WorkflowCases
		who.send("GET", "/v1/workflow/cases?box="+box, nil, 200, &result)
		if result.Total != expected {
			t.Fatalf("分组 %s 期望 %d，实际 %d", box, expected, result.Total)
		}
	}
	viewer.send("GET", path(), nil, 404, nil)
	count(author, "started", 1)
	count(a, "todo", 1)
	action(author, "approve", "", 403)
	action(author, "cc", cc.ID, 200)
	count(viewer, "cc", 1)
	action(viewer, "approve", "", 403)
	action(author, "remind", "", 200)
	action(author, "remind", "", 429)
	action(a, "transfer", applicant.ID, 400)
	action(a, "transfer", third.ID, 200)
	count(a, "done", 1)
	count(d, "todo", 1)
	stale := v.Revision
	action(b, "approve", "", 200)
	d.send("POST", path(), p.WorkflowAction{Action: "approve", Revision: stale}, 409, nil)
	action(d, "approve", "", 200)
	if v.Step != "sequence" {
		t.Fatal("会签未完成")
	}
	count(b, "todo", 0)
	action(a, "approve", "", 200)
	count(b, "todo", 1)
	action(b, "approve", "", 200)
	if v.Step != "final" {
		t.Fatal("顺签未到负责人节点")
	}

	edit := design
	edit.Name = "支出审批第二版"
	admin.send("POST", "/v1/workflows", edit, 200, &design)
	admin.send("POST", "/v1/workflows/expense/disable", p.Revision{Revision: design.Revision}, 200, nil)
	in.EventID, in.Version = identity.ID(), design.Version
	author.send("POST", "/v1/workflow/cases", in, 409, nil)
	var emitted string
	app.publisher = func(c *request, tx *sql.Tx, name, resource string) error {
		if name == "WorkflowApproved" && resource == v.ID {
			return errors.New("测试事务失败")
		}
		return nil
	}
	action(admin, "approve", "", 500)
	count(admin, "todo", 1)
	app.publisher = func(c *request, tx *sql.Tx, name, resource string) error {
		if name == "WorkflowApproved" && resource == v.ID {
			emitted = resource
		}
		return nil
	}
	action(admin, "approve", "", 200)
	if emitted != v.ID || v.State != "approved" || v.Version != 1 || v.JobID == "" {
		t.Fatal("旧版审批没有原子提交关联任务和结果")
	}
	job := must(app.Jobs().Detail(ctx, v.JobID))
	if job.Job.Method != "system_summary" || job.Job.Event != "workflow.approved" {
		t.Fatal("审批联动任务配置错误")
	}
	var record p.WorkflowDetail
	viewer.send("GET", path(), nil, 200, &record)
	if len(record.Actions) != 0 || len(record.History) < 9 || !slices.ContainsFunc(record.History, func(h p.WorkflowEvent) bool { return h.Actor == ownerUser.ID && h.Action == "approve" }) {
		t.Fatal("审批记录不完整")
	}
	action(admin, "approve", "", 409)
	design.Revision++
	admin.send("POST", "/v1/workflows", design, 200, &design)
	in.EventID, in.Version = identity.ID(), design.Version
	author.send("POST", "/v1/workflow/cases", in, 200, &v)
	if v.Step != "either" {
		t.Fatal("未命中或签分支")
	}
	action(b, "approve", "", 200)
	count(a, "todo", 0)
	action(admin, "reject", "", 200)
	if v.State != "rejected" {
		t.Fatal("驳回失败")
	}
	in.EventID = identity.ID()
	author.send("POST", "/v1/workflow/cases", in, 200, &v)
	action(author, "withdraw", "", 200)
	if v.State != "withdrawn" {
		t.Fatal("撤回失败")
	}
	count(b, "todo", 0)

	admin.send("PUT", "/v1/users/"+applicant.ID+"/access", p.AccessChange{Role: "user", Unit: "root", Revision: applicant.Revision}, 200, nil)
	now = now.Add(61 * time.Second)
	author.sms("13811119131", "", 200)
	admin.send("PUT", "/v1/teams/office", p.OrgTeam{Key: "office", Name: "负责人", Kind: "lead", Unit: "root", Leader: first.ID, Enabled: true}, 200, nil)
	admin.send("POST", "/v1/workflows", p.WorkflowDesign{Key: "leave", Name: "请假申请", Published: true, Steps: []p.WorkflowStep{{Key: "leader", Name: "负责人", Mode: "any", Assignee: "leader"}}}, 200, &design)
	in.Key, in.EventID, in.Version = design.Key, identity.ID(), design.Version
	author.send("POST", "/v1/workflow/cases", in, 200, &v)
	count(a, "todo", 1)
	action(a, "approve", "", 200)
	var notices p.NoticeCount
	author.send("GET", "/v1/inbox/count", nil, 200, &notices)
	if notices.Unread < 4 {
		t.Fatal("审批通知未送达")
	}
	// 顺签中尚未接到任务的用户，在撤回后也不能查看申请内容。
	admin.send("POST", "/v1/workflows", p.WorkflowDesign{Key: "seq", Name: "依次审批", Published: true, Steps: []p.WorkflowStep{{Key: "seq", Name: "初审", Mode: "sequence", Assignee: "user", Targets: []string{first.ID, third.ID}}}}, 200, &design)
	in.Key, in.EventID, in.Version = design.Key, identity.ID(), design.Version
	author.send("POST", "/v1/workflow/cases", in, 200, &v)
	d.send("GET", path(), nil, 404, nil)
	action(author, "withdraw", "", 200)
	d.send("GET", path(), nil, 404, nil)
}
