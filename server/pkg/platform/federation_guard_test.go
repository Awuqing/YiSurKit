package platform

import (
	"testing"
	"time"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func TestPasswordGuardDatabase(t *testing.T) {
	now := time.Date(2032, 7, 4, 3, 2, 1, 0, time.UTC)
	cfg := newConfig(t)
	cfg.Modules = []string{"federation", "messages"}
	cfg.Clock = func() time.Time { return now }
	if db := systemTestOptions(t, "YISURKIT_GUARD_TEST"); db.Driver != "" {
		cfg.Database = ""
		cfg.DatabaseOptions = db
		cfg.RequireEmptyDatabase = true
	}
	app := must(Open(ctx, cfg))
	defer app.Close()
	admin := &federationBrowser{t: t, app: app}
	current := admin.sms(owner, "", 200)
	admin.send("POST", "/v1/security/passwords/"+current.User.ID+"/reset", p.Revision{Revision: current.User.Revision}, 403, nil)

	member := &federationBrowser{t: t, app: app}
	const phone = "13881000219"
	const email = "guard@example.test"
	user := member.sms(phone, "", 200)
	credentials := p.AccountCredentials{Account: "sample_guard", Password: "Reset-Sample-2032"}
	member.send("PUT", "/v1/session/account", credentials, 200, nil)
	member.send("PUT", "/v1/session/email", member.email(email, "bind"), 200, nil)
	member.send("GET", "/v1/security/passwords", nil, 403, nil)
	var pair p.AccessPair
	member.send("POST", "/v1/auth/token", p.Empty{}, 200, &pair)

	login := &federationBrowser{t: t, app: app}
	// 预置接近阈值的状态，验证不同入口使用同一行、锁定期间不延期、验证码可用。
	must(app.db.ExecContext(ctx, "INSERT INTO kit_fed_password_guard(user_id,failures,started_at,locked_until,required_at) VALUES(?,?,?,0,0)", user.User.ID, passwordFailureLimit-1, now.Unix()))
	login.send("POST", "/v1/auth/accounts", p.AccountCredentials{Account: email, Password: "invalid"}, 401, nil)
	login.send("POST", "/v1/auth/accounts", credentials, 401, nil)
	login.send("POST", "/v1/auth/accounts", p.AccountCredentials{Account: phone, Password: credentials.Password}, 401, nil)
	var events p.NoticeCount
	member.send("GET", "/v1/inbox/count", nil, 200, &events)
	if events.Unread != 1 {
		t.Fatal("锁定应产生一次提醒")
	}
	var list p.PasswordAccounts
	admin.send("GET", "/v1/security/passwords?restricted=true&keyword=GUARD", nil, 200, &list)
	if list.Total != 1 || list.Items[0].ID != user.User.ID || list.Items[0].LockedUntil != now.Unix()+passwordWindow || !list.Items[0].CanReset {
		t.Fatal("锁定状态错误")
	}
	now = now.Add(61 * time.Second)
	login.send("POST", "/v1/auth/email/sessions", login.email(email, "login"), 200, nil)
	login.send("POST", "/v1/auth/accounts", p.AccountCredentials{Account: email, Password: "invalid"}, 401, nil)
	now = now.Add((passwordWindow - 61) * time.Second)
	login.send("POST", "/v1/auth/accounts", credentials, 200, nil)
	admin.send("GET", "/v1/security/passwords?restricted=true", nil, 200, &list)
	if list.Total != 0 {
		t.Fatal("等待期结束且成功登录后仍受限")
	}

	endpoint := "/v1/security/passwords/" + user.User.ID + "/reset"
	admin.send("GET", "/v1/security/passwords?keyword=sample_guard", nil, 200, &list)
	rev := p.Revision{Revision: list.Items[0].Revision}
	admin.send("POST", endpoint, rev, 403, nil)
	admin.sms(owner, "", 200)
	admin.send("POST", endpoint, p.Revision{}, 409, nil)
	admin.send("POST", endpoint, rev, 200, nil)
	admin.send("POST", endpoint, rev, 409, nil)
	member.send("GET", "/v1/session", nil, 401, nil)
	login.send("GET", "/v1/session", nil, 401, nil)
	login.send("POST", "/v1/auth/refresh", p.AccessRefresh{RefreshToken: pair.RefreshToken}, 401, nil)
	admin.send("GET", "/v1/security/passwords?restricted=true", nil, 200, &list)
	if list.Total != 1 || list.Items[0].RequiredAt != now.Unix() || list.Items[0].CanReset {
		t.Fatal("待改密状态错误")
	}

	var problem p.Problem
	login.send("POST", "/v1/auth/accounts", credentials, 403, &problem)
	if problem.Code != "password_reset_required" {
		t.Fatal("未提示重新验证身份")
	}
	login.send("POST", "/v1/auth/email/sessions", login.email(email, "login"), 403, nil)
	login.sms(phone, "", 403)
	now = now.Add(61 * time.Second)
	ch := login.email(email, "recover")
	change := p.AccountEnrollment{Email: email, ChallengeID: ch.ChallengeID, Code: ch.Code, Password: credentials.Password}
	login.send("POST", "/v1/auth/recover", change, 400, nil)
	change.Password = "Changed-Sample-2033"
	login.send("POST", "/v1/auth/recover", change, 200, nil)
	login.send("POST", "/v1/auth/accounts", credentials, 401, nil)
	credentials.Password = change.Password
	login.send("POST", "/v1/auth/accounts", credentials, 200, nil)
	admin.send("GET", "/v1/security/passwords?restricted=true", nil, 200, &list)
	if list.Total != 0 {
		t.Fatal("完成改密后未解除限制")
	}
}
