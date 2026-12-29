package platform

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/oxs"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

// 通过实际的认证、CSRF、权限和 SDK 路由进行进程内 HTTP 验收，不访问外部存储。
type oxsPeer struct {
	t       *testing.T
	app     *Server
	cookie  *http.Cookie
	session p.Session
}

func (b *oxsPeer) call(method, path string, input, output any, status int) []byte {
	b.t.Helper()
	var body []byte
	if input != nil {
		body = must(json.Marshal(input))
	}
	r := httptest.NewRequest(method, "http://127.0.0.1"+path, bytes.NewReader(body))
	r.RemoteAddr = "127.0.0.1:12345"
	if b.cookie != nil {
		r.AddCookie(b.cookie)
		r.Header.Set("X-CSRF-Token", b.session.CSRFToken)
	}
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	b.app.ServeHTTP(w, r)
	if w.Code != status {
		var problem p.Problem
		_ = json.Unmarshal(w.Body.Bytes(), &problem)
		b.t.Fatalf("%s 预期状态 %d，实际 %d %s %s", method, status, w.Code, problem.Code, problem.Message)
	}
	if cookies := w.Result().Cookies(); len(cookies) > 0 {
		b.cookie = cookies[0]
	}
	if output != nil {
		if err := json.Unmarshal(w.Body.Bytes(), output); err != nil {
			b.t.Fatal(err)
		}
	}
	return w.Body.Bytes()
}
func oxsLogin(t *testing.T, s *Server, phone string) *oxsPeer {
	t.Helper()
	b := &oxsPeer{t: t, app: s}
	var challenge p.Challenge
	b.call("POST", "/v1/auth/sms", p.ChallengeRequest{Phone: phone}, &challenge, 200)
	b.call("POST", "/v1/auth/sessions", p.LoginRequest{Phone: phone, ChallengeID: challenge.ChallengeID, Code: challenge.LocalCode}, &b.session, 200)
	return b
}
func (b *oxsPeer) find(name string) p.OxsAsset {
	b.t.Helper()
	var result p.OxsAssets
	b.call("GET", "/v1/oxs/media?name="+name, nil, &result, 200)
	if result.Total != 1 {
		b.t.Fatalf("找不到唯一文件 %s，命中 %d", name, result.Total)
	}
	return result.Items[0]
}
func (b *oxsPeer) upload(name string, data []byte, prior *p.OxsAsset, reuse bool) p.File {
	b.t.Helper()
	input := p.OxsBegin{Name: name, Sample: data[:min(len(data), 512)], Size: int64(len(data)), Digest: oxs.Digest(data), Folder: "文档/合同", Category: "验收"}
	if prior != nil {
		input.Replace = prior.File.ID
		input.Revision = prior.Revision
	}
	var u p.OxsUpload
	b.call("POST", "/v1/oxs/uploads", input, &u, 200)
	if u.Reused != reuse || u.PartSize != oxs.PartSize {
		b.t.Fatal("分片或去重不符")
	}
	endpoint := "/v1/oxs/uploads/" + u.ID
	if !u.Reused {
		for i := oxs.Count(input.Size) - 1; i >= 0; i-- {
			part := p.OxsPart{Index: i, Data: data[i*oxs.PartSize : min((i+1)*oxs.PartSize, len(data))]}
			b.call("PUT", endpoint+"/part", part, nil, 200)
			if i == 1 {
				b.call("PUT", endpoint+"/part", part, nil, 200)
				b.call("POST", endpoint+"/finish", nil, nil, 409)
				var next p.OxsUpload
				b.call("POST", "/v1/oxs/uploads", input, &next, 200)
				if next.ID != u.ID || !slices.Contains(next.Parts, i) {
					b.t.Fatal("没有复用已校验的分片")
				}
			}
		}
	}
	var f p.File
	b.call("POST", endpoint+"/finish", nil, &f, 200)
	if f.Digest != input.Digest || f.Size != input.Size {
		b.t.Fatal("合并摘要不符")
	}
	return f
}
func TestOxsLifecycle(t *testing.T) {
	cfg := newConfig(t)
	cfg.Modules = []string{"oxs"}
	cfg.DataDir = t.TempDir()
	opts := systemTestOptions(t, "YISURKIT_OXS_TEST")
	if opts.Driver != "" {
		cfg.Database = ""
		cfg.DatabaseOptions = opts
		cfg.RequireEmptyDatabase = true
	}
	now := time.Now().Unix()
	cfg.Clock = func() time.Time { return time.Unix(now, 0) }
	app, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	admin := oxsLogin(t, app, owner)
	other := oxsLogin(t, app, "19900000003")
	var policy p.OxsPolicy
	var old p.File
	admin.call("POST", "/v1/files", p.Upload{Name: "old.txt", Data: []byte("historical")}, &old, 200)
	// 模拟升级前只有 kit_files 和宿主存储的旧记录。
	if _, err = app.db.ExecContext(ctx, "DELETE FROM kit_oxs_media WHERE file_id=?", old.ID); err != nil {
		t.Fatal(err)
	}
	policy = oxs.Initial()
	policy.Nodes = []p.OxsNode{{Alias: "east", Driver: "local", Capacity: 64 << 20}, {Alias: "west", Driver: "local"}}
	policy.Default = "east"
	policy.Rules = []p.OxsRule{{Module: "files", Media: "text/*", Node: "west"}}
	policy.TrashDays = 7
	admin.call("PUT", "/v1/oxs", policy, &policy, 200)
	if policy.Revision != 1 {
		t.Fatal("策略版本错误")
	}
	admin.call("PUT", "/v1/oxs", oxs.Initial(), nil, 409)
	other.call("GET", "/v1/oxs", nil, nil, 403)
	var probe p.OxsProbe
	admin.call("POST", "/v1/oxs/nodes/west/probe", nil, &probe, 200)
	if probe.Stage != "ok" {
		t.Fatal(probe.Stage)
	}
	var report p.File
	admin.call("POST", "/v1/files", p.Upload{Name: "report.txt", Data: []byte("report")}, &report, 200)
	if data, err := os.ReadFile(filepath.Join(cfg.DataDir, "oxs", "west", report.ID)); err != nil || string(data) != "report" {
		t.Fatal("旧接口未使用媒体类型和模块规则")
	}
	var dl p.Download
	admin.call("GET", "/v1/files/"+old.ID, nil, &dl, 200)
	if string(dl.Data) != "historical" {
		t.Fatal("旧内容丢失")
	}
	bad := policy
	bad.Nodes = bad.Nodes[:1]
	bad.Rules = []p.OxsRule{}
	admin.call("PUT", "/v1/oxs", bad, nil, 409)
	admin.call("POST", "/v1/files", p.Upload{Name: "fake.png", Data: []byte("untrusted")}, nil, 422)
	data := bytes.Repeat([]byte("正文"), 110000)
	a := admin.upload("alpha.txt", data, nil, false)
	duplicate := admin.upload("duplicate.txt", data, nil, true)
	if duplicate.ID == a.ID {
		t.Fatal("重复内容复用了逻辑记录")
	}
	other.upload("isolated.txt", data, nil, false)
	var status p.OxsStatus
	admin.call("GET", "/v1/oxs", nil, &status, 200)
	if status.Space[1].Files != 3 || status.Space[1].Physical != 2*int64(len(data)) || status.Space[1].Bytes != 3*int64(len(data)) {
		t.Fatalf("空间统计或越权去重错误 %+v", status.Space)
	}
	other.call("GET", "/v1/files/"+a.ID, nil, nil, 404)
	admin.call("DELETE", "/v1/files/"+duplicate.ID, nil, nil, 200)
	if _, err = app.cleanup(ctx); err != nil {
		t.Fatal(err)
	}
	admin.call("GET", "/v1/files/"+a.ID, nil, &dl, 200)
	if !bytes.Equal(dl.Data, data) {
		t.Fatal("移除重复引用损坏了内容")
	}
	asset := admin.find("alpha")
	if asset.Folder != "文档/合同" || asset.Media != "text/plain" {
		t.Fatal("目录或媒体识别不符")
	}
	change := func(action string, value p.OxsChange, status int) {
		t.Helper()
		value.Action = action
		value.Items = []p.OxsEdit{{ID: asset.File.ID, Revision: asset.Revision}}
		admin.call("POST", "/v1/oxs/media/change", value, nil, status)
	}
	change("access", p.OxsChange{Access: "user", Subject: other.session.User.ID}, 200)
	other.call("GET", "/v1/files/"+a.ID, nil, &dl, 200)
	asset = admin.find("alpha")
	change("access", p.OxsChange{Access: "private"}, 200)
	other.call("GET", "/v1/files/"+a.ID, nil, nil, 404)
	asset = admin.find("alpha")
	change("reference", p.OxsChange{Reference: "contract/123"}, 200)
	asset = admin.find("alpha")
	change("trash", p.OxsChange{}, 409)
	admin.call("DELETE", "/v1/files/"+a.ID, nil, nil, 409)
	change("reference", p.OxsChange{}, 200)
	asset = admin.find("alpha")
	var share p.OxsLink
	admin.call("POST", "/v1/oxs/media/"+a.ID+"/share", p.OxsShareOptions{Revision: asset.Revision, Uses: 1, ExpiresIn: 120}, &share, 200)
	guest := &oxsPeer{t: t, app: app}
	if !bytes.Equal(guest.call("GET", share.Path, nil, nil, 200), data) {
		t.Fatal("临时链接内容不符")
	}
	guest.call("GET", share.Path, nil, nil, 404)
	admin.upload("new.txt", []byte("new"), &asset, false)
	var versions p.OxsAssets
	admin.call("GET", "/v1/oxs/media?view=versions&parent="+a.ID, nil, &versions, 200)
	if len(versions.Items) != 1 {
		t.Fatal("缺少历史版本")
	}
	latest := admin.find("alpha")
	asset = versions.Items[0]
	change("recover", p.OxsChange{ParentRevision: latest.Revision}, 200)
	asset = admin.find("alpha")
	if asset.File.Digest != a.Digest {
		t.Fatal("恢复版本失败")
	}
	change("trash", p.OxsChange{}, 200)
	admin.call("GET", "/v1/files/"+a.ID, nil, nil, 404)
	var trash p.OxsAssets
	admin.call("GET", "/v1/oxs/media?view=trash", nil, &trash, 200)
	if len(trash.Items) != 1 {
		t.Fatal("回收站不完整")
	}
	asset = trash.Items[0]
	change("restore", p.OxsChange{}, 200)
	var moved p.OxsMoved
	admin.call("POST", "/v1/oxs/migrate", p.OxsMove{Revision: policy.Revision, Source: "west", Target: "east"}, &moved, 200)
	if moved.Migrated != report.ID || moved.Remaining != 0 {
		t.Fatal("迁移进度不符")
	}
	if _, err = app.cleanup(ctx); err != nil {
		t.Fatal(err)
	}
	admin.call("GET", "/v1/files/"+report.ID, nil, &dl, 200)
	if string(dl.Data) != "report" {
		t.Fatal("迁移后内容不一致")
	}
	policy.Quotas = []p.OxsQuota{{Kind: "user", Subject: other.session.User.ID, Capacity: int64(len(data))}}
	admin.call("PUT", "/v1/oxs", policy, &policy, 200)
	other.call("POST", "/v1/files", p.Upload{Name: "quota.txt", Data: []byte("x")}, nil, 409)
	large := bytes.Repeat([]byte("01234567"), (5<<20)/8)
	file := admin.upload("large.txt", large, nil, false)
	var part p.OxsPart
	admin.call("GET", fmt.Sprintf("/v1/oxs/media/%s/part?index=9&digest=%s", file.ID, file.Digest), nil, &part, 200)
	if !bytes.Equal(part.Data, large[9*oxs.PartSize:]) {
		t.Fatal("大文件末片不一致")
	}
	admin.call("GET", "/v1/files/"+file.ID, nil, nil, 404)
	loc, err := location(ctx, app.db, file.ID)
	if err != nil {
		t.Fatal(err)
	}
	store, err := app.oxs().Store(loc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Get(ctx, loc.Keys[0]); err != nil {
		t.Fatal("缺少待清理的分片")
	}
	asset = admin.find("large")
	change("trash", p.OxsChange{}, 200)
	verifyOxsFolder(t, admin, other)
	now += 8 * 86400
	if _, err = app.cleanup(ctx); err != nil {
		t.Fatal(err)
	}
	for _, key := range loc.Keys {
		if _, err = store.Get(ctx, key); err == nil {
			t.Fatal("过期文件分片未清理")
		}
	}
	var copies int
	if err = app.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM kit_files WHERE id=?", file.ID).Scan(&copies); err != nil || copies != 0 {
		t.Fatal("过期文件元数据未清理")
	}
	if !strings.HasPrefix(share.Path, "/v1/oxs/open/") {
		t.Fatal("临时链接路径错误")
	}
}

func TestOxsDisabledCompatibility(t *testing.T) {
	cfg := newConfig(t)
	now := time.Now()
	cfg.Clock = func() time.Time { return now }
	cfg.DataDir = t.TempDir()
	cfg.Modules = []string{}
	s := must(Open(ctx, cfg))
	var tables int
	if e := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM sqlite_schema WHERE type='table' AND name LIKE 'kit_oxs_%'").Scan(&tables); e != nil || tables != 0 || s.oxs() != nil {
		t.Fatal("未启用模块的空库不应安装 OXS")
	}
	b := oxsLogin(t, s, owner)
	var f p.File
	b.call("POST", "/v1/files", p.Upload{Name: "before.txt", Data: []byte("before")}, &f, 200)
	s.Close()
	now = now.Add(time.Hour)
	cfg.Modules = []string{"oxs"}
	s = must(Open(ctx, cfg))
	b = oxsLogin(t, s, owner)
	b.call("GET", "/v1/files/"+f.ID, nil, nil, 200)
	b.call("POST", "/v1/oxs/media/change", p.OxsChange{Action: "trash", Items: []p.OxsEdit{{ID: f.ID}}}, nil, 200)
	policy := oxs.Initial()
	policy.Nodes = []p.OxsNode{{Alias: "next", Driver: "local"}}
	policy.Default = "next"
	b.call("PUT", "/v1/oxs", policy, nil, 200)
	live := b.upload("live.txt", []byte("alive"), nil, false)
	s.Close()
	now = now.Add(time.Hour)
	cfg.Modules = []string{}
	s = must(Open(ctx, cfg))
	defer s.Close()
	b = oxsLogin(t, s, owner)
	b.call("GET", "/v1/oxs", nil, nil, 404)
	b.call("GET", "/v1/files/"+f.ID, nil, nil, 404)
	var dl p.Download
	b.call("GET", "/v1/files/"+live.ID, nil, &dl, 200)
	if string(dl.Data) != "alive" {
		t.Fatal("禁用后无法按旧位置读取文件")
	}
}

func verifyOxsFolder(t *testing.T, admin, other *oxsPeer) {
	t.Helper()
	folder := "移交_目录/资料"
	admin.call("POST", "/v1/oxs/folders", p.OxsFolderChange{Action: "set", Path: folder, Access: "user", Subject: other.session.User.ID}, nil, 200)
	var ticket p.OxsTicketInfo
	admin.call("POST", "/v1/oxs/ticket", p.OxsTicketRequest{Folder: folder + "/子目录", Reference: "sales/42", ExpiresIn: 600}, &ticket, 200)
	_, raw, _ := strings.Cut(ticket.Path, "?oxs_ticket=")
	raw, _, _ = strings.Cut(raw, "#")
	if raw == "" {
		t.Fatal("缺少扫码凭证")
	}
	other.call("POST", "/v1/oxs/ticket", p.OxsTicketRequest{Ticket: raw}, nil, 404)
	msg := []byte("mobile upload")
	in := p.OxsBegin{Ticket: raw, Folder: "干扰目标", Sample: msg, Name: "mobile.txt", Size: int64(len(msg)), Digest: oxs.Digest(msg)}
	var u p.OxsUpload
	admin.call("POST", "/v1/oxs/uploads", in, &u, 200)
	if u.ExpiresAt != ticket.ExpiresAt {
		t.Fatal("扫码有效期未绑定")
	}
	endpoint := "/v1/oxs/uploads/" + u.ID
	admin.call("PUT", endpoint+"/part", p.OxsPart{Data: msg}, nil, 200)
	var file p.File
	admin.call("POST", endpoint+"/finish", nil, &file, 200)
	admin.call("POST", "/v1/oxs/uploads", in, nil, 404)
	a := admin.find("mobile")
	if a.Access != "user" || a.Reference != "sales/42" || a.Folder != ticket.Folder {
		t.Fatal("扫码目标或目录权限错误")
	}
	other.call("GET", "/v1/files/"+file.ID, nil, nil, 200)
	var list p.OxsAssets
	other.call("GET", "/v1/oxs/media?reference=sales%2F42", nil, &list, 200)
	if list.Total != 0 {
		t.Fatal("未授权的业务引用泄露")
	}
	var folders p.OxsFolders
	admin.call("GET", "/v1/oxs/folders", nil, &folders, 200)
	if len(folders.Items) != 1 || folders.Items[0].Revision != 1 {
		t.Fatal("目录版本错误")
	}
	admin.call("POST", "/v1/oxs/folders", p.OxsFolderChange{Action: "move", Path: folder, Target: "归档", Revision: 1}, nil, 200)
	if admin.find("mobile").Folder != "归档/子目录" {
		t.Fatal("移动子目录失败")
	}
	admin.call("POST", "/v1/oxs/folders", p.OxsFolderChange{Action: "set", Path: "归档", Access: "private", Revision: 2}, nil, 200)
	other.call("GET", "/v1/files/"+file.ID, nil, nil, 404)
	admin.call("POST", "/v1/oxs/folders", p.OxsFolderChange{Action: "remove", Path: "归档", Revision: 3}, nil, 409)
	admin.call("POST", "/v1/oxs/folders", p.OxsFolderChange{Action: "set", Path: "空文件夹", Access: "scope"}, nil, 200)
	admin.call("POST", "/v1/oxs/folders", p.OxsFolderChange{Action: "remove", Path: "空文件夹", Revision: 1}, nil, 200)
	const dirs = "/v1/oxs/folders"
	for _, path := range []string{"本周/甲", "本周/乙"} {
		admin.call("POST", dirs, p.OxsFolderChange{Path: path, Action: "set", Access: "private"}, nil, 200)
	}
	batch := p.OxsFolderChange{Action: "move", Target: "下周", Items: []p.OxsFolderItem{{Path: "本周/甲", Revision: 1}, {Path: "本周/乙", Revision: 2}}}
	admin.call("POST", dirs, batch, nil, 409)
	batch.Items[1].Revision = 1
	other.call("POST", dirs, batch, nil, 409)
	admin.call("POST", dirs, batch, nil, 200)
	batch.Action = "set"
	batch.Access = "scope"
	batch.Target = ""
	batch.Items = []p.OxsFolderItem{{Path: "下周/甲", Revision: 2}, {Path: "下周/乙", Revision: 2}}
	admin.call("POST", dirs, batch, nil, 200)
	batch.Action = "remove"
	batch.Items[0].Revision = 3
	batch.Items[1].Revision = 3
	admin.call("POST", dirs, batch, nil, 200)
	batch.Items[1].Path = "下周/甲/子"
	admin.call("POST", dirs, batch, nil, 400)
	admin.call("GET", dirs, nil, &folders, 200)
	if len(folders.Items) != 1 {
		t.Fatal("批量移动、授权或删除目录不完整")
	}

}
