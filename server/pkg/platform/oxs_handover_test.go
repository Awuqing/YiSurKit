package platform

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/jobs"
	"github.com/Awuqing/YiSurKit/server/pkg/notify"
	"github.com/Awuqing/YiSurKit/server/pkg/oxs"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/sdk"
)

func TestOxsHandover(t *testing.T) {
	opts := systemTestOptions(t, "YISURKIT_OXS_HANDOVER_TEST")
	f := start(t, func(cfg *Config) {
		cfg.Modules = []string{"organization", "oxs", "designer", "tickets", "messages", "jobs", "federation"}
		cfg.Senders = map[string]notify.Sender{"email": notify.SenderFunc(func(context.Context, notify.Message) error { return nil })}
		cfg.Tasks = map[string]TaskHandler{"proof": {Async: &jobs.Method{
			Definition: p.JobMethod{Name: "回执归档", Parameters: []p.JobParameter{{Name: "file", Kind: "string", Required: true}}},
			Run:        func(context.Context, *jobs.Execution) (jobs.Result, error) { return jobs.Result{}, nil },
		}}}
		if opts.Driver != "" {
			cfg.Database = ""
			cfg.DatabaseOptions = opts
			cfg.RequireEmptyDatabase = true
		}
	})
	a := f.admin
	must(a.SaveUnit(ctx, "archive", p.Unit{Key: "archive", Name: "资料室", Parent: "root", Enabled: true}))
	role := must(a.ChangeRole(ctx, "filers", p.RoleChange{Name: "文件归档", Scope: "all", Permissions: []string{"files", "messages.send"}}))
	source := must(a.CreateUser(ctx, p.NewUser{Phone: "19900000075", Name: "移交人", Role: role.Key, Unit: "root"}, sdk.NewKey()))
	target := must(a.CreateUser(ctx, p.NewUser{Phone: "19900000076", Name: "接收人", Role: "user", Unit: "archive"}, sdk.NewKey()))
	from, _ := f.login("19900000075")
	to, _ := f.login("19900000076")
	pair := p.HandoverPair{Source: source.ID, Target: target.ID}
	preview := func() p.HandoverPlan { return must(a.HandoverPreview(ctx, pair)) }
	move := p.HandoverInput{Source: source.ID, Target: target.ID, Kinds: []string{"files"}, Reason: "轮岗文件交接"}
	upload := func(name string) p.File {
		file := must(from.Upload(ctx, p.Upload{Name: name + ".txt", Data: []byte(name)}))
		must(from.OxsChange(ctx, p.OxsChange{Action: "access", Access: "private", Items: []p.OxsEdit{{ID: file.ID, Revision: 1}}}))
		return file
	}
	change := func(file p.File, v p.OxsChange) {
		v.Items = []p.OxsEdit{{ID: file.ID, Revision: 2}}
		must(from.OxsChange(ctx, v))
	}
	// 业务引用不一定写在 OXS 元数据中，必须分别检查实际引用关系。
	ticketFile := upload("ticket")
	ticket := must(from.OpenTicket(ctx, p.OpenTicket{Subject: "咨询", Category: "反馈", Body: "查看附件", Priority: 1, FileID: ticketFile.ID}))
	mail := upload("mail")
	must(from.PublishNotice(ctx, p.AnnouncementInput{EventID: sdk.NewKey(), Kind: "notice", Audience: "self", Channels: []string{"email"}, Subject: "文件", Body: "附已归档文件", Attachment: mail.ID, SendAt: f.clock.Load() + 3600}))
	formFile := upload("form")
	doc := p.DesignerDocument{Key: "borrow", Kind: "form", Title: "借用", Scope: "role", Viewers: []string{"*"}, Submitters: []string{role.Key}, Fields: []p.DesignerField{{Kind: "file", Key: "proof", Label: "凭证", Required: true}}}
	doc = must(a.DesignerSave(ctx, doc.Key, p.DesignerSave{Document: doc, Publish: true}))
	must(from.DesignerSubmit(ctx, doc.Key, p.DesignerInput{Version: doc.Version, Values: []p.DesignerValue{{Key: "proof", Value: formFile.ID}}}))
	change(upload("contract"), p.OxsChange{Action: "reference", Reference: "purchase/42"})
	change(upload("shared"), p.OxsChange{Action: "access", Access: "user", Subject: target.ID})
	change(upload("folder"), p.OxsChange{Action: "move", Folder: "archive"})
	change(upload("expires"), p.OxsChange{Action: "expires", ExpiresAt: f.clock.Load() + 3600})
	change(upload("trash"), p.OxsChange{Action: "trash"})
	link := upload("link")
	must(from.OxsShare(ctx, link.ID, p.OxsShareOptions{Revision: 2, Uses: 1, ExpiresIn: 300}))
	for i, start := range []int64{0, f.clock.Load() + 3600} {
		name := fmt.Sprintf("grant-%d.txt", i)
		file := must(from.Upload(ctx, p.Upload{Name: name, Data: []byte(name)}))
		must(a.GrantResource(ctx, p.ResourceGrantInput{Kind: "file", Action: "read", ResourceID: file.ID, Subject: "role", SubjectID: "user", Reason: "部门审阅", Starts: start}))
		must(from.OxsChange(ctx, p.OxsChange{Action: "access", Access: "private", Items: []p.OxsEdit{{ID: file.ID, Revision: 1}}}))
	}
	upload("conflict")
	must(to.Upload(ctx, p.Upload{Name: "conflict.txt", Data: []byte("x")}))
	must(from.Upload(ctx, p.Upload{Name: "scope.txt", Data: []byte("scope")}))
	begin := func(client *sdk.Client, name string, file p.File, finish bool) p.OxsUpload {
		data := []byte(name)
		req := p.OxsBegin{Name: name + ".txt", Sample: data, Size: int64(len(data)), Digest: oxs.Digest(data)}
		if file.ID != "" {
			req.Replace, req.Name, req.Revision = file.ID, file.Name, 2
		}
		session := must(client.OxsBegin(ctx, req))
		if finish {
			must(client.OxsPart(ctx, session.ID, p.OxsPart{Data: data}))
			must(client.OxsFinish(ctx, session.ID))
		}
		return session
	}
	begin(from, "inprogress", upload("pending"), false)
	begin(from, "nextversion", upload("version"), true)
	job := func(file p.File) p.JobSpec {
		return p.JobSpec{Method: "proof", Arguments: encoded(map[string]string{"file": file.ID})}
	}
	must(a.SubmitJob(ctx, p.JobSubmit{Spec: job(upload("queued")), IdempotencyKey: sdk.NewKey()}))
	must(a.SaveJobSchedule(ctx, "attachments", p.JobSchedule{Name: "归档", Kind: "cron", Timezone: "Asia/Shanghai", Expression: "15 8 * * *", Spec: job(upload("scheduled")), Enabled: true}))
	shared := upload("reused")
	data := []byte("reused")
	reused := must(from.OxsBegin(ctx, p.OxsBegin{Name: "duplicate.txt", Sample: data, Size: shared.Size, Digest: shared.Digest}))
	if !reused.Reused {
		t.Fatal("测试未命中复用对象")
	}
	duplicate := must(from.OxsFinish(ctx, reused.ID))
	must(from.OxsChange(ctx, p.OxsChange{Action: "access", Access: "private", Items: []p.OxsEdit{{ID: duplicate.ID, Revision: 1}}}))
	if plan := preview(); len(plan.Groups) != 0 {
		t.Fatal("包含非个人或有关联的文件", plan.Groups)
	}

	plain := upload("plain")
	second := upload("second")
	plan := preview()
	if len(plan.Groups) != 1 || plan.Groups[0].Count != 2 || plan.Groups[0].Kind != "files" || plan.Groups[0].Blocked != "" {
		t.Fatal("私人文件交接范围错误", plan.Groups)
	}
	none := must(a.ChangeRole(ctx, "reader", p.RoleChange{Name: "只读", Scope: "self", Permissions: []string{"users.read"}}))
	noFile := must(a.CreateUser(ctx, p.NewUser{Phone: "19900000077", Name: "只读账号", Role: none.Key, Unit: "archive"}, sdk.NewKey()))
	denial := must(a.HandoverPreview(ctx, p.HandoverPair{Source: source.ID, Target: noFile.ID}))
	if len(denial.Groups) != 1 || !strings.Contains(denial.Groups[0].Blocked, "文件权限") {
		t.Fatal("接收人权限未校验", denial.Groups)
	}
	reserve := begin(to, "reserved", p.File{}, false)
	policy := oxs.Initial()
	set := func(q p.OxsQuota) {
		policy.Quotas = []p.OxsQuota{q}
		policy = must(a.OxsPolicy(ctx, policy))
	}
	for _, q := range []p.OxsQuota{
		{Kind: "unit", Subject: "archive", Capacity: plain.Size + second.Size + 1},
		{Kind: "user", Subject: target.ID, Capacity: plain.Size + second.Size + 1},
		{Kind: "user", Subject: target.ID, Capacity: 1024, MaxUpload: 4},
	} {
		set(q)
		blocked := preview()
		if len(blocked.Groups) != 1 || blocked.Groups[0].Blocked == "" {
			t.Fatal("配额或分片预留未计入", q.Kind)
		}
		move.Stamp = blocked.Stamp
		_, err := a.Handover(ctx, move)
		wantCode(t, err, "handover_blocked")
	}
	must(to.OxsAbort(ctx, reserve.ID))
	set(p.OxsQuota{Kind: "unit", Subject: "archive", Capacity: plain.Size + second.Size + 1})
	move.Stamp = preview().Stamp
	change(plain, p.OxsChange{Action: "category", Category: "交接"})
	_, err := a.Handover(ctx, move)
	wantCode(t, err, "handover_changed")
	must(from.Download(ctx, second.ID))
	move.Stamp = preview().Stamp
	_, err = to.Download(ctx, plain.ID)
	wantCode(t, err, "not_found")
	entry := must(a.Handover(ctx, move))
	if len(entry.Groups) != 1 || entry.Groups[0].Count != 2 || len(preview().Groups) != 0 {
		t.Fatal("交接记录不一致", entry.Groups)
	}
	for _, file := range []p.File{plain, second} {
		_, err = from.Download(ctx, file.ID)
		wantCode(t, err, "not_found")
		d := must(to.Download(ctx, file.ID))
		if d.File.OwnerID != target.ID || d.File.Digest != file.Digest || oxs.Digest(d.Data) != file.Digest {
			t.Fatal("文件内容、定位或归属发生错误")
		}
		var seen int
		if e := f.app.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM audit_logs WHERE resource_id=? AND actor_id=? AND action='Upload'", file.ID, source.ID).Scan(&seen); e != nil || seen != 1 {
			t.Fatal("原上传事件丢失", e)
		}
	}
	assets := must(to.OxsAssets(ctx, p.OxsSearch{Name: plain.Name}))
	if assets.Total != 1 || assets.Items[0].Revision != 4 || assets.Items[0].Access != "private" || assets.Items[0].Category != "交接" {
		t.Fatal("未保留元数据或修订号")
	}
	must(from.DownloadTicketFile(ctx, ticket.ID, ticketFile.ID))
	for _, file := range []p.File{formFile, mail, link} {
		if d := must(from.Download(ctx, file.ID)); d.File.OwnerID != source.ID {
			t.Fatal("业务附件被移动")
		}
	}
}

func TestOxsHandoverDisabledHistory(t *testing.T) {
	cfg := newConfig(t)
	now := time.Now()
	cfg.Clock = func() time.Time { return now }
	cfg.Modules = []string{"oxs", "organization", "designer", "tickets"}
	app := must(Open(ctx, cfg))
	t.Cleanup(func() { app.Close() })
	admin := oxsLogin(t, app, owner)
	from := oxsLogin(t, app, "19900000079")
	files := make([]p.File, 3)
	for i, name := range []string{"form", "ticket", "personal"} {
		from.call("POST", "/v1/files", p.Upload{Name: name + ".txt", Data: []byte(name)}, &files[i], 200)
	}
	// 管理员在原文件可见时提交，随后原所有者收回共享权限。
	doc := p.DesignerDocument{Key: "proof", Title: "票据登记", Kind: "form", Scope: "role", Viewers: []string{"*"}, Submitters: []string{"admin"}, Fields: []p.DesignerField{{Kind: "file", Key: "bill", Label: "票据", Required: true}}}
	admin.call("PUT", "/v1/designer/docs/proof", p.DesignerSave{Document: doc, Publish: true}, &doc, 200)
	admin.call("POST", "/v1/designer/docs/proof/entries", p.DesignerInput{Version: doc.Version, Values: []p.DesignerValue{{Key: "bill", Value: files[0].ID}}}, nil, 200)
	from.call("POST", "/v1/tickets", p.OpenTicket{Subject: "测试", Category: "咨询", Body: "回复", Priority: 1, FileID: files[1].ID}, nil, 200)
	var items []p.OxsEdit
	for _, file := range files {
		items = append(items, p.OxsEdit{ID: file.ID, Revision: 1})
	}
	from.call("POST", "/v1/oxs/media/change", p.OxsChange{Action: "access", Access: "private", Items: items}, nil, 200)
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour)
	cfg.Modules = []string{"organization", "oxs"}
	app = must(Open(ctx, cfg))
	admin = oxsLogin(t, app, owner)
	pair := p.HandoverPair{Source: from.session.User.ID, Target: admin.session.User.ID}
	preview := func() p.HandoverPlan {
		var result p.HandoverPlan
		admin.call("GET", "/v1/handover/preview?source="+pair.Source+"&target="+pair.Target, nil, &result, 200)
		return result
	}
	if groups := preview().Groups; !slices.Equal(groups, []p.HandoverGroup{{Kind: "files", Count: 1}}) {
		t.Fatal("历史附件未正确过滤", groups)
	}
	// 此处仅改变隔离测试库，模拟重启时历史提交无法再读。
	must(app.db.ExecContext(ctx, "UPDATE kit_designer_entries SET sealed_data='invalid' WHERE doc_key='proof'"))
	groups := preview().Groups
	if len(groups) != 1 || groups[0].Blocked == "" {
		t.Fatal("历史引用无法核实时不能移交")
	}
}

func TestOxsHandoverBatches(t *testing.T) {
	f := start(t, func(cfg *Config) { cfg.Modules = []string{"organization", "oxs"} })
	_, source := f.login("19900000078")
	pair := p.HandoverPair{Source: source.User.ID, Target: f.session.User.ID}
	for i := 0; i <= handoverSize; i++ {
		id := fmt.Sprintf("file%03d", handoverSize-i)
		must(f.app.db.ExecContext(ctx, "INSERT INTO kit_files(id,owner,name,size,digest,created) VALUES(?,?,?,?,?,?)", id, pair.Source, id+".txt", 1, oxs.Digest([]byte("x")), f.clock.Load()))
		must(f.app.db.ExecContext(ctx, `INSERT INTO kit_oxs_media(file_id,node_alias,object_key,loc_json,media_type,access_mode)
		VALUES(?,'default',?,?,'text/plain','private')`, id, id, encoded(oxs.Base(id))))
	}
	policy := oxs.Initial()
	policy.Quotas = []p.OxsQuota{{Kind: "unit", Subject: "root", Capacity: handoverSize + 1}}
	must(f.admin.OxsPolicy(ctx, policy))
	for n, want := range []int{handoverSize, 1} {
		plan := must(f.admin.HandoverPreview(ctx, pair))
		expected := []p.HandoverGroup{{Kind: "files", Count: want, More: n == 0}}
		if !slices.Equal(plan.Groups, expected) {
			t.Fatal("分页或同部门空间重复计费", plan.Groups)
		}
		must(f.admin.Handover(ctx, p.HandoverInput{Source: pair.Source, Target: pair.Target, Kinds: []string{"files"}, Stamp: plan.Stamp, Reason: "交接私人文件"}))
		var owner string
		if err := f.app.db.QueryRowContext(ctx, "SELECT owner FROM kit_files WHERE id='file100'").Scan(&owner); err != nil || (owner == pair.Source) != (n == 0) {
			t.Fatal("交接顺序不稳定", err)
		}
	}
}

func TestOxsHandoverWithoutMediaLibrary(t *testing.T) {
	f := start(t, func(cfg *Config) { cfg.Modules = []string{"organization"} })
	from, source := f.login("19900000078")
	_, target := f.login("19900000079")
	pair := p.HandoverPair{Source: source.User.ID, Target: target.User.ID}
	file := must(from.Upload(ctx, p.Upload{Name: "交接资料.txt", Data: []byte("ordinary")}))
	grant := must(f.admin.GrantResource(ctx, p.ResourceGrantInput{Kind: "file", ResourceID: file.ID, Action: "read", Subject: "user", SubjectID: pair.Target, Reason: "临时查阅"}))
	plan := must(f.admin.HandoverPreview(ctx, pair))
	if slices.ContainsFunc(plan.Groups, func(g p.HandoverGroup) bool { return g.Kind == "files" }) {
		t.Fatal("普通文件没有明确的个人私有标记，不能加入交接")
	}
	_, err := f.admin.Handover(ctx, p.HandoverInput{Source: pair.Source, Target: pair.Target, Kinds: []string{"files"}, Stamp: plan.Stamp, Reason: "移交工作"})
	if err == nil || must(from.Download(ctx, file.ID)).File.OwnerID != pair.Source {
		t.Fatal("未启用媒体库时不应改动普通文件所有者")
	}
	grants := must(f.admin.ResourceGrants(ctx, p.ResourceGrantQuery{ResourceID: file.ID}))
	if grants.Total != 1 || grants.Items[0].ID != grant.ID {
		t.Fatal("未发生交接的文件授权应原样保留")
	}
}
