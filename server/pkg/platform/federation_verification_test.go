package platform

import (
	"context"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/notify"
	"net/http/httptest"
	"testing"
	"time"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func TestVerificationSender(t *testing.T) {
	cfg := newConfig(t)
	cfg.Local = false
	cfg.Modules = []string{"federation"}
	cfg.Origin = "https://identity.example.test"
	cfg.Secret = []byte(random(32))
	var sent []notify.Message
	cfg.Senders = map[string]notify.Sender{"sms": notify.SenderFunc(func(_ context.Context, m notify.Message) error {
		sent = append(sent, m)
		if len(sent) > 2 {
			return notify.ErrDelivery
		}
		return nil
	})}
	app := must(Open(ctx, cfg))
	defer app.Close()
	req := httptest.NewRequest("POST", cfg.Origin+"/v1/auth/factor/challenge", nil)
	c := app.newRequest(httptest.NewRecorder(), req, Operation{Name: "SendLoginFactor", Method: "POST", Path: req.URL.Path, Permission: "public"})
	intent := c.newVerification("member", "", "sms", "login", "binding")
	for range 2 {
		challenge := must(c.deliverVerification(intent, owner, ""))
		if challenge.LocalCode != "" {
			t.Fatal("非本机模式不应返回验证码")
		}
	}
	if len(sent) != 2 || sent[0].ID == sent[1].ID || sent[0].ID == intent.ID {
		t.Fatal("每次重发验证码必须使用独立投递编号")
	}
	if _, err := c.deliverVerification(intent, owner, ""); err == nil {
		t.Fatal("渠道失败不应激活新验证码")
	}
	var expected string
	if err := c.pending(app.db, "verification", intent.ID, &expected); err != nil || expected != identity.MAC(app.auth.Secret, "verify:"+intent.ID+":"+sent[1].Body) {
		t.Fatal("渠道失败不能替换上一次已接受的验证码")
	}
}
func TestDeliveryFactors(t *testing.T) {
	now := time.Date(2030, 7, 1, 8, 0, 0, 0, time.UTC)
	cfg := newConfig(t)
	cfg.Modules = []string{"federation", "messages"}
	cfg.Clock = func() time.Time { return now }
	if opts := systemTestOptions(t, "YISURKIT_FACTORS_TEST"); opts.Driver != "" {
		cfg.Database = ""
		cfg.RequireEmptyDatabase = true
		cfg.DatabaseOptions = opts
	}
	app := must(Open(ctx, cfg))
	defer app.Close()
	for i, method := range []string{"email", "sms"} {
		t.Run(method, func(t *testing.T) {
			a := &federationBrowser{app: app, t: t}
			b := &federationBrowser{app: app, t: t}
			phone := []string{"13881000271", "13881000272"}[i]
			email := method + "@example.test"
			a.sms(phone, "", 200)
			pw := p.AccountCredentials{Account: "member_" + method, Password: "First-Pass-2040"}
			a.send("PUT", "/v1/session/account", pw, 200, nil)
			a.send("PUT", "/v1/session/email", a.email(email, "bind"), 200, nil)
			const send = "/v1/session/verification/challenge"
			const auth = "/v1/auth/accounts"
			const second = "/v1/auth/factor/challenge"
			const factor = "/v1/session/factor"
			sendCode := p.VerificationRequest{Purpose: "setup", Method: method}
			if method == "sms" {
				sendCode.Phone = "13881000291"
				a.send("POST", send, sendCode, 400, nil)
				sendCode.Phone = phone
			}
			var setup p.VerificationChallenge
			a.send("POST", send, sendCode, 200, &setup)
			if setup.Method != method || len(setup.LocalCode) != 6 || len(setup.Recovery) != 43 {
				t.Fatal("验证渠道注册返回值错误")
			}
			a.send("POST", factor, p.OAuthFactor{OTP: setup.LocalCode}, 200, nil)
			b.send("POST", second, p.Empty{}, 403, nil)
			now = now.Add(61 * time.Second)
			b.send("POST", auth, pw, 403, nil)
			var info p.VerificationChallenge
			b.send("GET", "/v1/auth/factor", nil, 200, &info)
			if info.Method != method || info.RecoveryOnly {
				t.Fatal("密码主认证后应可选择绑定渠道")
			}
			var challenge p.VerificationChallenge
			b.send("POST", second, p.Empty{}, 200, &challenge)
			b.send("POST", second, p.Empty{}, 429, nil)
			var state p.Session
			pw.OTP = challenge.LocalCode
			b.send("POST", auth, pw, 200, &state)
			b.csrf = state.CSRFToken
			b.send("POST", auth, pw, 403, nil)
			var security p.OAuthChannels
			b.send("GET", "/v1/session/providers", nil, 200, &security)
			if !security.RecentCode || !security.MFA || security.FactorMethod != method {
				t.Fatal("缺少已复核状态")
			}
			now = now.Add(301 * time.Second)
			security = p.OAuthChannels{}
			b.send("GET", "/v1/session/providers", nil, 200, &security)
			if security.RecentCode {
				t.Fatal("已过期复核仍然有效")
			}
			sendCode.Purpose = "verify"
			b.send("POST", send, sendCode, 200, &challenge)
			a.send("POST", "/v1/session/verification", p.OAuthFactor{OTP: challenge.LocalCode}, 403, nil)
			b.send("POST", "/v1/session/verification", p.OAuthFactor{OTP: challenge.LocalCode}, 200, nil)
			b.send("POST", "/v1/session/verification", p.OAuthFactor{OTP: challenge.LocalCode}, 403, nil)
			b.send("GET", "/v1/session/providers", nil, 200, &security)
			if !security.RecentCode {
				t.Fatal("会话内身份复核未生效")
			}
			if method == "email" {
				a.send("POST", "/v1/auth/email/sessions", a.email(email, "login"), 403, nil)
			} else {
				a.sms(phone, "", 403)
			}
			a.send("GET", "/v1/auth/factor", nil, 200, &info)
			if !info.RecoveryOnly {
				t.Fatal("相同主认证与二次渠道不得重复使用")
			}
			a.send("POST", second, p.Empty{}, 403, nil)
			now = now.Add(61 * time.Second)
			sendCode.Purpose = "disable"
			b.send("POST", send, sendCode, 200, &challenge)
			b.send("DELETE", factor, p.OAuthFactor{OTP: challenge.LocalCode}, 200, nil)
			security = p.OAuthChannels{}
			b.send("GET", "/v1/session/providers", nil, 200, &security)
			if security.MFA {
				t.Fatal("停用后仍有已启用因子")
			}
			now = now.Add(5 * time.Minute)
		})
	}
}
