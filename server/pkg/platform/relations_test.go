package platform

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/sdk"
)

func TestRelationsAndRoleImpact(t *testing.T) {
	opts := systemTestOptions(t, "YISURKIT_RELATIONS_TEST")
	f := start(t, func(cfg *Config) {
		cfg.Modules = []string{"organization"}
		if opts.Driver != "" {
			cfg.Database = ""
			cfg.DatabaseOptions = opts
			cfg.RequireEmptyDatabase = true
		}
	})
	a := f.admin
	person := must(a.CreateUser(ctx, p.NewUser{Name: "同事", Phone: "19900011001", Role: "user"}, sdk.NewKey()))
	must(a.SaveUnit(ctx, "support", p.Unit{Key: "support", Name: "客户支持", Enabled: true, Parent: "root"}))
	must(a.ChangeRole(ctx, "support_read", p.RoleChange{Name: "支持查阅", Scope: "unit", Permissions: []string{"users.read"}}))
	must(a.ChangeRole(ctx, "supporter", p.RoleChange{Name: "客服", Scope: "self"}))
	person = must(a.ChangeAccess(ctx, person.ID, p.AccessChange{Unit: "support", Role: "supporter", Contact: &p.Contact{Name: "客服同事", Email: "service@example.invalid"}, Revision: person.Revision}))
	if person.Name != "客服同事" || person.Email != "service@example.invalid" || person.UnitName != "客户支持" {
		t.Fatal("资料或调岗未保存")
	}
	team := must(a.SaveOrgTeam(ctx, "cross_team", p.OrgTeam{Key: "cross_team", Unit: "root", Kind: "post", Name: "协助岗", Members: []string{person.ID}, Enabled: true}))
	report := must(a.OrgChanges(ctx, p.OrgChangeFilter{UserID: person.ID}))
	if report.Total != 3 {
		t.Fatal("缺少部门、主角色或兼职岗位记录", report)
	}
	must(a.GrantRole(ctx, p.RoleGrant{Subject: "role", SubjectID: "supporter", Role: "support_read", Reason: "继承", Ends: f.clock.Load() + 5}))
	must(a.GrantRole(ctx, p.RoleGrant{Subject: "team", SubjectID: team.Key, Role: "support_read", Reason: "支援", Ends: f.clock.Load() + 12}))
	impact := must(a.RoleImpact(ctx, "support_read", p.Page{}))
	if impact.Total != 1 || impact.Items[0].Primary || impact.Items[0].UserID != person.ID {
		t.Fatal("继承和岗位必须去重", impact)
	}
	f.clock.Add(6)
	if must(a.RoleImpact(ctx, "support_read", p.Page{})).Total != 1 {
		t.Fatal("未保留岗位来源")
	}
	f.clock.Add(7)
	if must(a.RoleImpact(ctx, "support_read", p.Page{})).Total != 0 {
		t.Fatal("到期授权被计入")
	}
	must(a.DeleteOrgTeam(ctx, team.Key, p.Revision{Revision: team.Revision}))
	if must(a.OrgChanges(ctx, p.OrgChangeFilter{UserID: person.ID})).Total != 4 {
		t.Fatal("未记录解除关联")
	}
	guest, _ := f.login("19900011001")
	_, e := guest.RoleImpact(ctx, "supporter", p.Page{})
	wantCode(t, e, "forbidden")
	_, e = guest.OrgChanges(ctx, p.OrgChangeFilter{})
	wantCode(t, e, "forbidden")
}

func TestAvatar(t *testing.T) {
	f := start(t, func(cfg *Config) { cfg.Modules = []string{} })
	var data bytes.Buffer
	if e := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 40, 40))); e != nil {
		t.Fatal(e)
	}
	v := p.Avatar{Data: "data:image/png;base64," + base64.StdEncoding.EncodeToString(data.Bytes())}
	saved := must(f.admin.SaveAvatar(ctx, v))
	if saved.Data == "" || saved.Revision != 1 || must(f.admin.Avatar(ctx)) != saved {
		t.Fatal("头像未保存")
	}
	guest, _ := f.login("19900011002")
	if must(guest.Avatar(ctx)).Data != "" {
		t.Fatal("不应读取他人头像")
	}
	_, err := f.admin.SaveAvatar(ctx, v)
	wantCode(t, err, "revision_conflict")
	_, err = guest.SaveAvatar(ctx, p.Avatar{Data: "data:image/png;base64,YWJj"})
	wantCode(t, err, "invalid_input")
	must(f.admin.SaveAvatar(ctx, p.Avatar{Revision: saved.Revision}))
	if must(f.admin.Avatar(ctx)).Data != "" {
		t.Fatal("头像未移除")
	}
}

func TestPolicyStreamAcrossInstances(t *testing.T) {
	var config Config
	f := start(t, func(cfg *Config) { cfg.Modules = []string{"organization"}; config = *cfg })
	peer := must(Open(ctx, config))
	defer peer.Close()
	server := httptest.NewServer(peer)
	defer server.Close()
	m := moduleLogin(t, server.URL, "19900011234")
	var current p.Session
	m.call(t, "GET", "/v1/session", "", 200, &current)
	must(f.admin.ChangeRole(ctx, "read_temporarily", p.RoleChange{Name: "临时查阅", Scope: "all", Permissions: []string{"users.read"}}))
	deadline, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req := must(http.NewRequestWithContext(deadline, "GET", server.URL+"/v1/session/changes", nil))
	resp := must(m.client.Do(req))
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode)
	}
	stream := bufio.NewScanner(resp.Body)
	read := func() string {
		for stream.Scan() {
			if line := stream.Text(); strings.HasPrefix(line, "data: ") {
				var v p.NoticeCount
				if json.Unmarshal([]byte(line[6:]), &v) != nil || v.PolicyVersion == "" {
					t.Fatal("无策略版本")
				}
				return v.PolicyVersion
			}
		}
		t.Fatal("没有收到权限更新", stream.Err())
		return ""
	}
	version := read()
	now := f.clock.Load()
	must(f.admin.GrantRole(ctx, p.RoleGrant{Subject: "user", SubjectID: current.User.ID, Role: "read_temporarily", Reason: "临时协助", Starts: now + 10, Ends: now + 20}))
	for _, at := range []int64{now, now + 10, now + 21} {
		f.clock.Store(at)
		newVersion := read()
		if newVersion == version {
			t.Fatal("信号未更新")
		}
		version = newVersion
		m.call(t, "GET", "/v1/session", "", 200, &current)
		if current.PolicyVersion != version || slices.Contains(current.Role.Permissions, "users.read") != (at == now+10) {
			t.Fatal("有效权限不符", at, current.Role)
		}
	}
}
