package platform

import (
	"testing"
	"time"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/sdk"
	"github.com/pquerna/otp/totp"
)

func TestCloseAccount(t *testing.T) {
	opts := systemTestOptions(t, "YISURKIT_CLOSE_TEST")
	f := start(t, func(cfg *Config) {
		if opts.Driver != "" {
			cfg.Database = ""
			cfg.DatabaseOptions = opts
			cfg.RequireEmptyDatabase = true
		}
	})
	a := f.admin
	b, s := f.login("19900000022")
	id := s.User.ID
	mk := func(u p.User) p.CloseAccount {
		return p.CloseAccount{Confirm: u.ID, Reason: "岗位已交接", Revision: u.Revision}
	}
	_, e := b.CloseAccount(ctx, id, mk(s.User))
	wantCode(t, e, "forbidden")
	_, e = a.CloseAccount(ctx, f.session.User.ID, mk(f.session.User))
	wantCode(t, e, "forbidden")
	_, e = a.CloseAccount(ctx, id, mk(s.User))
	wantCode(t, e, "account_active")
	team := must(a.SaveOrgTeam(ctx, "sales", p.OrgTeam{Key: "sales", Kind: "group", Name: "销售", Enabled: true, Leader: id}))
	disabled := must(a.ChangeAccess(ctx, id, p.AccessChange{Role: "user", Unit: "root", Disabled: true, Revision: s.User.Revision}))
	_, e = b.Session(ctx)
	wantCode(t, e, "unauthorized")
	_, e = a.CloseAccount(ctx, id, mk(disabled))
	wantCode(t, e, "handover_required")
	team.Leader = ""
	team.Members = nil
	must(a.SaveOrgTeam(ctx, team.Key, team))
	disabled = must(a.Users(ctx, p.UsersQuery{UserID: id})).Items[0]
	if !disabled.CanClose || disabled.ClosedAt != 0 {
		t.Fatal("停用用户未显示注销入口")
	}
	x := mk(disabled)
	x.Confirm = ""
	_, e = a.CloseAccount(ctx, id, x)
	wantCode(t, e, "invalid_input")
	must(a.CloseAccount(ctx, id, mk(disabled)))
	closed := must(a.Users(ctx, p.UsersQuery{UserID: id})).Items[0]
	if closed.CanClose || closed.ClosedAt == 0 || !closed.Disabled || closed.Revision <= disabled.Revision || closed.Unit != "" {
		t.Fatalf("注销状态错误 %+v", closed)
	}
	_, e = a.ChangeAccess(ctx, id, p.AccessChange{Role: "user", Revision: closed.Revision})
	wantCode(t, e, "account_closed")
	_, e = a.CloseAccount(ctx, id, mk(closed))
	wantCode(t, e, "account_closed")
	_, e = a.CreateUser(ctx, p.NewUser{Phone: "19900000022", Name: "保留原身份", Role: "user"}, sdk.NewKey())
	wantCode(t, e, "account_exists")
}
func TestClosureWithModulesOff(t *testing.T) {
	cfg := newConfig(t)
	app := must(Open(ctx, cfg))
	b := federationBrowser{t: t, app: app}
	b.sms(owner, "", 200)
	var u p.User
	other := federationBrowser{t: t, app: app}
	other.sms("19900000026", "", 200)
	var session p.Session
	other.send("GET", "/v1/session", nil, 200, &session)
	id := session.User.ID
	b.send("PUT", "/v1/users/"+id+"/access", p.AccessChange{Role: "user", Disabled: true, Revision: session.User.Revision}, 200, &u)
	app.Close()
	cfg.Modules = []string{}
	core := must(Open(ctx, cfg))
	defer core.Close()
	admin := b
	admin.app = core
	admin.send("POST", "/v1/users/"+id+"/close", p.CloseAccount{Revision: u.Revision, Confirm: id, Reason: "离职归档"}, 200, nil)
	admin.send("PUT", "/v1/users/"+id+"/access", p.AccessChange{Role: "user", Revision: u.Revision + 1}, 409, nil)
}

func TestCloseAccountMFA(t *testing.T) {
	now := time.Now().UTC()
	cfg := newConfig(t)
	cfg.Clock = func() time.Time { return now }
	app := must(Open(ctx, cfg))
	defer app.Close()
	b := federationBrowser{t: t, app: app}
	b.sms(owner, "", 200)
	u := federationBrowser{t: t, app: app}
	u.sms("19900000026", "", 200)
	var session p.Session
	u.send("GET", "/v1/session", nil, 200, &session)
	id := session.User.ID
	var disabled p.User
	b.send("PUT", "/v1/users/"+id+"/access", p.AccessChange{Role: "user", Revision: session.User.Revision, Disabled: true}, 200, &disabled)
	var setup p.FactorSetup
	b.send("POST", "/v1/session/factor/setup", p.Empty{}, 200, &setup)
	first := must(totp.GenerateCode(setup.Secret, now))
	b.send("POST", "/v1/session/factor", p.OAuthFactor{OTP: first}, 200, nil)
	var list p.Users
	b.send("GET", "/v1/users?userId="+id, nil, 200, &list)
	if !list.CloseOTP {
		t.Fatal("注销前未提示动态验证码")
	}
	endpoint := "/v1/users/" + id + "/close"
	in := p.CloseAccount{Revision: disabled.Revision, Reason: "测试完毕", Confirm: id}
	b.send("POST", endpoint, in, 403, nil)
	in.OTP = first
	b.send("POST", endpoint, in, 403, nil)
	now = now.Add(31 * time.Second)
	in.OTP = must(totp.GenerateCode(setup.Secret, now))
	b.send("POST", endpoint, in, 200, nil)
}
