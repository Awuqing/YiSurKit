package platform

import (
	"testing"
	"time"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/pquerna/otp/totp"
)

func (f *federationBrowser) email(address, purpose string) p.EmailLogin {
	f.t.Helper()
	path := "/v1/auth/email"
	if purpose == "bind" {
		path = "/v1/session/email/challenge"
	}
	var ch p.Challenge
	f.send("POST", path, p.EmailChallenge{Email: address, Purpose: purpose}, 200, &ch)
	if len(ch.LocalCode) != 6 {
		f.t.Fatal("本机验证码应为六位")
	}
	return p.EmailLogin{Email: address, ChallengeID: ch.ChallengeID, Code: ch.LocalCode}
}

func testFederationEnrollment(t *testing.T, app *Server, now *time.Time) {
	t.Helper()
	const address = "verified@example.com"
	const otherAddress = "alternate@example.com"
	const first = "Secure-Mail-2040"
	device := &federationBrowser{t: t, app: app}
	other := &federationBrowser{t: t, app: app}
	var channels p.OAuthChannels
	device.send("GET", "/v1/auth/providers", nil, 200, &channels)
	if !channels.EmailEnabled || channels.VerifiedEmail != "" {
		t.Fatal("公开登录方式不应暴露用户邮箱")
	}
	ch := device.email(address, "register")
	device.send("POST", "/v1/auth/email", p.EmailChallenge{Email: address, Purpose: "login"}, 429, nil)
	device.send("POST", "/v1/auth/email/sessions", ch, 401, nil)
	in := p.AccountEnrollment{Account: "mail_sample", Password: "onlylowercase", Email: address, ChallengeID: ch.ChallengeID, Code: ch.Code}
	device.send("POST", "/v1/auth/register", in, 400, nil)
	in.Password = first
	var v p.Session
	device.send("POST", "/v1/auth/register", in, 200, &v)
	if v.AuthMethod != "email" || v.Owner || v.User.Email != address || v.User.Account != in.Account || v.CSRFToken == "" {
		t.Fatal("邮箱注册账号不正确")
	}
	device.csrf = v.CSRFToken
	device.send("GET", "/v1/security/apps", nil, 403, nil)
	other.send("POST", "/v1/auth/register", in, 401, nil)
	device.send("GET", "/v1/session/providers", nil, 200, &channels)
	if channels.VerifiedEmail != address {
		t.Fatal("安全邮箱关联失败")
	}
	var browsers p.LoginBrowsers
	device.send("GET", "/v1/session/browsers", nil, 200, &browsers)
	if len(browsers.Items) != 1 || !browsers.Items[0].Current || browsers.Items[0].AlertAt != 0 {
		t.Fatal("首次登录记录错误")
	}
	trust := "/v1/session/browsers/" + browsers.Items[0].ID
	device.send("PUT", trust, p.BrowserTrust{Trusted: true}, 200, nil)
	device.send("GET", "/v1/session/browsers", nil, 200, &browsers)
	if browsers.Items[0].TrustedUntil != now.Unix()+trustedLifetime {
		t.Fatal("登录设备信任期限错误")
	}

	device.send("PUT", "/v1/session/profile", p.Profile{Name: "核验用户", Email: otherAddress, Revision: v.User.Revision}, 200, nil)
	invalid := other.email(otherAddress, "recover")
	other.send("POST", "/v1/auth/recover", p.AccountEnrollment{Email: invalid.Email, Password: "New-Message-2040", ChallengeID: invalid.ChallengeID, Code: invalid.Code}, 401, nil)
	other.send("POST", "/v1/auth/accounts", p.AccountCredentials{Account: otherAddress, Password: first}, 401, nil)
	other.send("POST", "/v1/auth/accounts", p.AccountCredentials{Account: address, Password: first}, 200, &v)
	other.csrf = v.CSRFToken
	other.send("PUT", trust, p.BrowserTrust{Trusted: true}, 403, nil)
	var notice p.NoticeCount
	device.send("GET", "/v1/inbox/count", nil, 200, &notice)
	if notice.Unread != 1 {
		t.Fatal("未收到新设备登录提醒")
	}

	*now = now.Add(61 * time.Second)
	normal := other.email(address, "login")
	other.send("POST", "/v1/auth/email/sessions", normal, 200, &v)
	other.csrf = v.CSRFToken
	other.send("POST", "/v1/auth/email/sessions", normal, 401, nil)
	binding := device.email(otherAddress, "bind")
	other.send("PUT", "/v1/session/email", binding, 403, nil)
	device.send("PUT", "/v1/session/email", binding, 200, nil)
	other.send("GET", "/v1/session", nil, 401, nil)
	device.send("GET", "/v1/session/browsers", nil, 200, &browsers)
	for _, b := range browsers.Items {
		if b.TrustedUntil != 0 {
			t.Fatal("绑定安全邮箱后没有撤销设备信任")
		}
	}

	*now = now.Add(61 * time.Second)
	reset := other.email(otherAddress, "recover")
	update := p.AccountEnrollment{Password: first, Email: otherAddress, ChallengeID: reset.ChallengeID, Code: reset.Code}
	other.send("POST", "/v1/auth/recover", update, 400, nil)
	update.Password = "Recovered-Account-2041"
	other.send("POST", "/v1/auth/recover", update, 200, &v)
	other.csrf = v.CSRFToken
	device.send("GET", "/v1/session", nil, 401, nil)
	device.send("POST", "/v1/auth/accounts", p.AccountCredentials{Account: otherAddress, Password: first}, 401, nil)
	device.send("POST", "/v1/auth/accounts", p.AccountCredentials{Account: address, Password: update.Password}, 401, nil)
	device.send("POST", "/v1/auth/accounts", p.AccountCredentials{Account: otherAddress, Password: update.Password}, 200, nil)
	other.send("PUT", trust, p.BrowserTrust{Trusted: false}, 200, nil)
	device.send("GET", "/v1/session", nil, 401, nil)

	const phone = "13911119231"
	var sms p.Challenge
	device.send("POST", "/v1/auth/sms", p.ChallengeRequest{Phone: phone}, 200, &sms)
	mobile := p.AccountEnrollment{Account: "mobile_signup", Password: first, Phone: phone, ChallengeID: sms.ChallengeID, Code: sms.LocalCode}
	device.send("POST", "/v1/auth/register", mobile, 200, &v)
	if v.AuthMethod != "sms" || v.User.Account != mobile.Account {
		t.Fatal("手机注册账号不正确")
	}
	device.send("POST", "/v1/auth/accounts", p.AccountCredentials{Account: phone, Password: first}, 200, nil)
	*now = now.Add(61 * time.Second)
	device.send("POST", "/v1/auth/sms", p.ChallengeRequest{Phone: phone}, 200, &sms)
	mobile.ChallengeID, mobile.Code, mobile.Account, mobile.Password = sms.ChallengeID, sms.LocalCode, "", "Reset-Mobile-2041"
	device.send("POST", "/v1/auth/recover", mobile, 200, nil)
	device.send("POST", "/v1/auth/accounts", p.AccountCredentials{Account: phone, Password: first}, 401, nil)
}

func TestFederationDisabled(t *testing.T) {
	now := time.Date(2030, 4, 12, 13, 14, 15, 0, time.UTC)
	cfg := newConfig(t)
	cfg.Clock = func() time.Time { return now }
	cfg.Modules = []string{"federation"}
	app := must(Open(ctx, cfg))
	f := &federationBrowser{t: t, app: app}
	f.sms(owner, "", 200)
	var setup p.FactorSetup
	f.send("POST", "/v1/session/factor/setup", p.Empty{}, 200, &setup)
	f.send("POST", "/v1/session/factor", p.OAuthFactor{OTP: must(totp.GenerateCode(setup.Secret, now))}, 200, nil)
	app.Close()
	cfg.Modules = []string{}
	app = must(Open(ctx, cfg))
	defer app.Close()
	now = now.Add(time.Minute)
	f = &federationBrowser{t: t, app: app}
	f.sms(owner, "", 403)
	f.sms("13800002048", "", 200)
}
