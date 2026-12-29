package platform

import (
	"database/sql"
	"errors"
	"net/http"
	"net/url"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func (s *Server) externalEndpoint(name string, fn func(*request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c := s.newRequest(w, r, Operation{Name: name, Method: r.Method, Permission: "public"})
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		if r.Method == http.MethodHead || len(r.URL.RawQuery) > 8192 {
			writeProblem(w, c.id, denied)
			return
		}
		if err := c.limit("oauth:"+name+":"+c.ip, 120, 60); err != nil {
			writeProblem(w, c.id, err)
			return
		}
		fn(c)
	}
}

func loginChannels(c *request, _ p.Empty) (p.OAuthChannels, error) {
	result := p.OAuthChannels{Items: []p.OAuthChannel{}, EmailEnabled: c.s.emailAvailable()}
	for _, name := range providerNames {
		if c.s.federation().enabled(name) {
			result.Items = append(result.Items, p.OAuthChannel{Provider: name, Enabled: true})
		}
	}
	return result, nil
}
func linkedChannels(c *request, _ p.Empty) (p.OAuthChannels, error) {
	result := p.OAuthChannels{Items: []p.OAuthChannel{}, EmailEnabled: c.s.emailAvailable()}
	links, err := storage.List(c.ctx(), c.s.db, "SELECT provider,created_at FROM kit_fed_links WHERE user_id=?", []any{c.login.UserID}, func(row scanner) (p.OAuthChannel, error) {
		v := p.OAuthChannel{Bound: true}
		err := row.Scan(&v.Provider, &v.BoundAt)
		return v, err
	})
	if err != nil {
		return result, err
	}
	for _, name := range providerNames {
		item := p.OAuthChannel{Provider: name}
		for _, link := range links {
			if link.Provider == name {
				item = link
			}
		}
		item.Enabled = c.s.federation().enabled(name)
		if item.Enabled || item.Bound {
			result.Items = append(result.Items, item)
		}
	}
	err = c.s.db.QueryRowContext(c.ctx(), "SELECT coalesce((SELECT factor_type FROM kit_fed_mfa WHERE user_id=? AND confirmed=1),''),coalesce((SELECT address FROM kit_fed_emails WHERE user_id=?),'')", c.login.UserID, c.login.UserID).Scan(&result.FactorMethod, &result.VerifiedEmail)
	result.MFA = result.FactorMethod != ""
	result.RecentCode = c.recentCode()
	result.SMSAvailable = c.session.User.Phone != "" && (c.s.cfg.Local || c.s.cfg.Senders["sms"] != nil)
	return result, err
}

type providerIntent struct{ UID, Session, Provider, Subject string }

func (c *request) providerCookie(name, value string, age int) {
	http.SetCookie(c.w, &http.Cookie{Name: c.s.cookieName + "_" + name, Value: value, Path: c.s.cfg.BasePath + "/v1/auth", MaxAge: age,
		HttpOnly: true, Secure: !c.s.cfg.Local, SameSite: http.SameSiteLaxMode})
}
func (c *request) callbackURL(name string) string {
	return c.s.cfg.Origin + c.s.cfg.BasePath + "/v1/auth/providers/" + name + "/callback"
}

func providerStart(c *request, _ p.Empty) (p.OAuthRedirect, error) {
	var out p.OAuthRedirect
	if err := c.checkLoginIP(); err != nil {
		return out, err
	}
	provider, ok := c.s.federation().providers[c.path("provider")]
	if !ok {
		return out, missing
	}
	if err := c.limit("provider:"+c.ip, 30, 300); err != nil {
		return out, err
	}
	binding := c.op.Name == "OAuthBind"
	if binding {
		if err := c.confirmedLogin(); err != nil {
			return out, err
		}
	}
	state, browser := random(24), random(32)
	proof := state + "." + browser
	verifier := identity.MAC(c.s.auth.Secret, "oauth-pkce:"+proof)
	err := storage.Write(c.ctx(), c.s.db, func(tx *sql.Tx) error {
		in := providerIntent{Provider: provider.Name}
		if binding {
			if err := c.authenticate(tx); err != nil {
				return err
			}
			in.UID, in.Session = c.login.UserID, c.login.ID
		}
		return c.ticket(tx, "provider", proof, in, 300)
	})
	if err != nil {
		return out, err
	}
	if provider.Name == "oidc" {
		out.URL, err = c.s.federation().oidc.AuthorizationURL(c.ctx(), c.callbackURL(provider.Name), state, verifier)
		if err != nil {
			return out, fail(503, "provider_unavailable", "暂时无法连接企业身份源")
		}
	} else {
		out.URL, err = provider.AuthorizationURL(c.callbackURL(provider.Name), state, verifier)
	}
	if err == nil {
		c.providerCookie("state", browser, 300)
	}
	return out, err
}

func providerUnbind(c *request, _ p.Empty) (p.Empty, error) {
	if err := c.confirmedLogin(); err != nil {
		return p.Empty{}, err
	}
	name := c.path("provider")
	return mutate(c, nil, name, func(tx *sql.Tx) (p.Empty, error) {
		uid := c.login.UserID
		err := identity.Updated(tx.ExecContext(c.ctx(), "DELETE FROM kit_fed_links WHERE user_id=? AND provider=?", uid, name))
		if err != nil {
			return p.Empty{}, err
		}
		// 关联的 API 和外部应用令牌随原会话级联撤销。
		_, err = tx.ExecContext(c.ctx(), "DELETE FROM sessions WHERE user_id=? AND id IN (SELECT session_id FROM kit_methods WHERE method=?)", uid, "oauth:"+name)
		return p.Empty{}, err
	})
}

func oauthCallback(c *request) {
	status, err := completeProvider(c)
	if err != nil {
		status = "failed"
		if errors.Is(err, passwordResetRequired) {
			status = "reset"
		}
		c.s.auth.Failed(c.ctx(), c.metadata(), "oauth")
	}
	// 不将授权码、state、供应商错误或任意 return URL 带入页面。
	http.Redirect(c.w, c.r, c.s.cfg.BasePath+"/?oauth="+status, http.StatusSeeOther)
}

func completeProvider(c *request) (string, error) {
	provider, ok := c.s.federation().providers[c.path("provider")]
	if !ok {
		return "", denied
	}
	q, err := url.ParseQuery(c.r.URL.RawQuery)
	key := "code"
	if provider.Name == "dingtalk" {
		key = "authCode"
	}
	if err != nil || len(q[key]) != 1 || len(q["state"]) != 1 || q.Has("error") || len(q.Get("state")) != 32 {
		return "", denied
	}
	cookie, err := c.r.Cookie(c.s.cookieName + "_state")
	if err != nil || len(cookie.Value) != 43 {
		return "", denied
	}
	proof := q.Get("state") + "." + cookie.Value
	var in providerIntent
	err = storage.Write(c.ctx(), c.s.db, func(tx *sql.Tx) error {
		if err := c.consume(tx, "provider", proof, &in); err != nil {
			return err
		}
		if in.Provider != provider.Name {
			return denied
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	c.providerCookie("state", "", -1)
	verifier := identity.MAC(c.s.auth.Secret, "oauth-pkce:"+proof)
	var subject string
	if provider.Name == "oidc" {
		f := c.s.federation()
		if q.Has("iss") && (len(q["iss"]) != 1 || q.Get("iss") != f.issuer) {
			return "", denied
		}
		subject, err = f.oidc.Exchange(c.ctx(), q.Get(key), c.callbackURL(provider.Name), verifier)
	} else {
		subject, err = provider.Exchange(c.ctx(), c.s.federation().transport, q.Get(key), c.callbackURL(provider.Name), verifier)
	}
	if err != nil {
		return "", err
	}
	in.Subject = identity.MAC(c.s.auth.Secret, "oauth-subject:"+provider.Name+"\x00"+provider.ClientID+"\x00"+subject)
	status := "ok"
	var second string
	err = storage.Write(c.ctx(), c.s.db, func(tx *sql.Tx) error {
		if err := c.s.lockSystem(c.ctx(), tx); err != nil {
			return err
		}
		if in.Session != "" {
			v, err := c.s.auth.LookupSession(c.ctx(), tx, in.UID, in.Session)
			if err != nil {
				return err
			}
			if err = checkLoginSession(c, tx, v); err != nil {
				return err
			}
			if v.Method != "sms" && v.Method != "email" || c.now()-v.Created > 300 {
				return denied
			}
			if err = revisionUpdated(tx.ExecContext(c.ctx(), "INSERT INTO kit_fed_links(provider,subject_hash,user_id,created_at) VALUES(?,?,?,?)",
				in.Provider, in.Subject, in.UID, c.now())); err != nil {
				return err
			}
			status = "linked"
			return identity.Audit(c.ctx(), tx, in.UID, "OAuthBind", in.Provider, c.id, c.now())
		}
		err := c.providerSession(tx, &in, "")
		if errors.Is(err, sql.ErrNoRows) {
			status = "unbound"
			return nil
		}
		if errors.Is(err, factorRequired) {
			second = random(32)
			status = "factor"
			return c.ticket(tx, "factor", second, in, 180)
		}
		return err
	})
	if err != nil {
		return "", err
	}
	if second != "" {
		c.providerCookie("factor", second, 180)
	}
	if status == "ok" {
		c.cookie(c.token, identity.Lifetime)
	}
	return status, nil
}

func (c *request) providerSession(tx *sql.Tx, in *providerIntent, otp string) error {
	if !c.s.federation().enabled(in.Provider) {
		return denied
	}
	var uid string
	err := tx.QueryRowContext(c.ctx(), "SELECT user_id FROM kit_fed_links WHERE provider=? AND subject_hash=?", in.Provider, in.Subject).Scan(&uid)
	if err != nil {
		return err
	}
	if in.UID != "" {
		// 二次验证期间解除或换绑后，不能使用旧票据登录另一账号。
		var active bool
		if uid != in.UID {
			return denied
		}
		if err := tx.QueryRowContext(c.ctx(), "SELECT EXISTS(SELECT 1 FROM kit_fed_mfa WHERE user_id=? AND confirmed=1)", uid).Scan(&active); err != nil {
			return err
		}
		if !active {
			return denied
		}
	}
	in.UID = uid
	return c.startSession(tx, uid, "oauth:"+in.Provider, otp)
}

func providerConfirm(c *request, in p.OAuthFactor) (p.Session, error) {
	cookie, err := c.r.Cookie(c.s.cookieName + "_factor")
	if err != nil || len(cookie.Value) != 43 {
		return p.Session{}, unauthorized
	}
	err = storage.Write(c.ctx(), c.s.db, func(tx *sql.Tx) error {
		if err := c.s.lockSystem(c.ctx(), tx); err != nil {
			return err
		}
		var pending providerIntent
		if err := c.consume(tx, "factor", cookie.Value, &pending); err != nil {
			return err
		}
		return c.providerSession(tx, &pending, in.OTP)
	})
	if err != nil {
		return p.Session{}, err
	}
	c.providerCookie("factor", "", -1)
	c.cookie(c.token, identity.Lifetime)
	return c.session, nil
}
