package platform

import (
	"crypto/hmac"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"github.com/Awuqing/YiSurKit/server/pkg/federation"
	"github.com/Awuqing/YiSurKit/server/pkg/httpkit"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

type authorization struct {
	Client, Redirect, State, Scope, Challenge, UID, Session string
	Revision                                                int64
}

func oauthError(c *request, status int, code string) {
	c.w.WriteHeader(status)
	_ = json.NewEncoder(c.w).Encode(map[string]string{"error": code})
}

func singleValues(v url.Values) bool {
	for _, args := range v {
		if len(args) != 1 {
			return false
		}
	}
	return true
}

// 外部应用只能请求已登记回调和身份范围。首次跨站跳转不读取 Cookie，
// 同站页面重新确认登录态和授权决定，不能仅靠嵌入链接取得授权码。
func oauthAuthorize(c *request) {
	q, err := url.ParseQuery(c.r.URL.RawQuery)
	a := authorization{Client: q.Get("client_id"), Redirect: q.Get("redirect_uri"), Scope: q.Get("scope"), State: q.Get("state"), Challenge: q.Get("code_challenge")}
	challenge, parseErr := base64.RawURLEncoding.Strict().DecodeString(a.Challenge)
	if err != nil || !singleValues(q) || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" ||
		len(a.Challenge) != 43 || parseErr != nil || len(challenge) != 32 || len(a.State) < 16 || len(a.State) > 256 || strings.IndexFunc(a.State, unicode.IsControl) >= 0 {
		oauthError(c, 400, "invalid_request")
		return
	}
	app, err := c.oauthApp(c.s.db, a.Client)
	if err != nil || !app.Enabled || a.Redirect != app.RedirectURI || a.Scope != "profile" && a.Scope != app.Scope {
		oauthError(c, 400, "invalid_request")
		return
	}
	a.Revision = app.Revision
	id, browser := random(24), random(32)
	err = storage.Write(c.ctx(), c.s.db, func(tx *sql.Tx) error {
		return c.ticket(tx, "consent", id+"."+browser, a, 300)
	})
	if err != nil {
		oauthError(c, 500, "server_error")
		return
	}
	c.consentCookie(browser, 300)
	http.Redirect(c.w, c.r, c.s.cfg.BasePath+"/?sso="+id, http.StatusSeeOther)
}

func (c *request) consentCookie(value string, age int) {
	http.SetCookie(c.w, &http.Cookie{Name: c.s.cookieName + "_consent", Value: value, Path: c.s.cfg.BasePath + "/v1/session/consent", MaxAge: age, HttpOnly: true, Secure: !c.s.cfg.Local, SameSite: http.SameSiteLaxMode})
}

func (c *request) consentProof(id string) (string, error) {
	values := c.r.CookiesNamed(c.s.cookieName + "_consent")
	if c.isBearer || len(values) != 1 || len(values[0].Value) != 43 || len(id) != 32 {
		return "", denied
	}
	return id + "." + values[0].Value, nil
}
func consentPrompt(c *request, in p.AuthorizationRequest) (p.AuthorizationPrompt, error) {
	var out p.AuthorizationPrompt
	proof, err := c.consentProof(in.Request)
	if err != nil {
		return out, err
	}
	var a authorization
	if err = c.pending(c.s.db, "consent", proof, &a); err != nil {
		return out, conflict
	}
	app, err := c.oauthApp(c.s.db, a.Client)
	if err != nil || !app.Enabled || app.Revision != a.Revision {
		return out, conflict
	}
	return p.AuthorizationPrompt{Name: app.Name, RedirectURI: a.Redirect, Scope: a.Scope}, nil
}

func consentDecision(c *request, in p.AuthorizationDecision) (p.OAuthRedirect, error) {
	proof, err := c.consentProof(in.Request)
	if err != nil {
		return p.OAuthRedirect{}, err
	}
	var a authorization
	var redirect p.OAuthRedirect
	err = storage.Write(c.ctx(), c.s.db, func(tx *sql.Tx) error {
		if err := c.s.lockSystem(c.ctx(), tx); err != nil {
			return err
		}
		if err := c.authenticate(tx); err != nil {
			return err
		}
		if err := c.consume(tx, "consent", proof, &a); err != nil {
			return conflict
		}
		app, err := c.oauthApp(tx, a.Client)
		if err != nil || !app.Enabled || app.Revision != a.Revision || app.RedirectURI != a.Redirect {
			return conflict
		}
		target, err := url.Parse(a.Redirect)
		if err != nil {
			return denied
		}
		q := url.Values{"state": {a.State}}
		action := "oauth.deny"
		if in.Allow {
			a.UID, a.Session = c.login.UserID, c.login.ID
			code := random(32)
			if err := c.ticket(tx, "authorization_code", code, a, 60); err != nil {
				return err
			}
			q.Set("code", code)
			action = "oauth.approve"
		} else {
			q.Set("error", "access_denied")
		}
		if target.RawQuery != "" {
			target.RawQuery += "&"
		}
		target.RawQuery += q.Encode()
		redirect.URL = target.String()
		return identity.Audit(c.ctx(), tx, c.login.UserID, action, a.Client, c.id, c.now())
	})
	if err == nil {
		c.consentCookie("", -1)
	}
	return redirect, err
}

func (c *request) clientForm() (url.Values, string, string, bool) {
	typ, _, err := mime.ParseMediaType(c.r.Header.Get("Content-Type"))
	if err != nil || typ != "application/x-www-form-urlencoded" || c.r.URL.RawQuery != "" {
		return nil, "", "", false
	}
	body, err := httpkit.ReadBody(c.r, 8192)
	if err != nil {
		return nil, "", "", false
	}
	v, err := url.ParseQuery(string(body))
	if err != nil || !singleValues(v) {
		return nil, "", "", false
	}
	id, secret := v.Get("client_id"), v.Get("client_secret")
	if h := c.r.Header.Values("Authorization"); len(h) != 0 {
		if len(h) != 1 || v.Has("client_secret") || v.Has("client_id") {
			return nil, "", "", false
		}
		var ok bool
		id, secret, ok = c.r.BasicAuth()
		if !ok {
			return nil, "", "", false
		}
	}
	return v, id, secret, len(id) == 22 && len(secret) == 43
}

var pkceVerifier = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)
var invalidClient = errors.New("应用认证失败")

func (c *request) oauthClient(tx *sql.Tx, id, secret string) (int64, error) {
	var hash string
	var revision int64
	err := tx.QueryRowContext(c.ctx(), "SELECT secret_hash,revision FROM kit_fed_apps WHERE id=? AND enabled=1"+lockRow(c.s.db), id).Scan(&hash, &revision)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !hmac.Equal([]byte(hash), []byte(identity.Digest(secret))) {
		return 0, invalidClient
	}
	return revision, err
}
func (c *request) clientError(err error) {
	switch {
	case errors.Is(err, limited):
		oauthError(c, 429, "temporarily_unavailable")
	case errors.Is(err, invalidClient):
		c.w.Header().Set("WWW-Authenticate", `Basic realm="OAuth"`)
		oauthError(c, 401, "invalid_client")
	case errors.Is(err, unauthorized), errors.Is(err, denied), errors.Is(err, identity.ErrExpired):
		oauthError(c, 400, "invalid_grant")
	default:
		oauthError(c, 500, "server_error")
	}
}

func oauthExchange(c *request) {
	form, id, secret, ok := c.clientForm()
	if !ok {
		c.clientError(invalidClient)
		return
	}
	code, verifier := form.Get("code"), form.Get("code_verifier")
	if form.Get("grant_type") != "authorization_code" || !pkceVerifier.MatchString(verifier) || len(code) != 43 {
		oauthError(c, 400, "invalid_request")
		return
	}
	if err := c.prepareAppLimits(); err != nil {
		c.clientError(err)
		return
	}
	token := random(32)
	var a authorization
	var lifetime int64
	var externalID string
	err := storage.Write(c.ctx(), c.s.db, func(tx *sql.Tx) error {
		rev, err := c.oauthClient(tx, id, secret)
		if err != nil {
			return err
		}
		if err = c.consume(tx, "authorization_code", code, &a); err != nil {
			return err
		}
		if a.Revision != rev || a.Client != id || a.Redirect != form.Get("redirect_uri") || !hmac.Equal([]byte(a.Challenge), []byte(federation.Challenge(verifier))) {
			return unauthorized
		}
		v, err := c.s.auth.LookupSession(c.ctx(), tx, a.UID, a.Session)
		if err != nil {
			return err
		}
		if err = checkLoginSession(c, tx, v); err != nil {
			return err
		}
		lifetime = min(accessLifetime, v.Expires-c.now())
		if lifetime <= 0 {
			return unauthorized
		}
		if err = c.chargeApplication(tx, id, a.UID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(c.ctx(), "DELETE FROM kit_fed_external WHERE expires_at<=?", c.now()); err != nil {
			return err
		}
		if _, err = tx.ExecContext(c.ctx(), `INSERT INTO kit_fed_external(token_hash,client_id,session_id,scope,expires_at) VALUES(?,?,?,?,?)`,
			identity.Digest(token), id, a.Session, a.Scope, c.now()+lifetime); err != nil {
			return err
		}
		externalID, err = c.watchGrant(tx, id, identity.Digest(token))
		if err != nil {
			return err
		}
		return c.audit(tx, a.UID, id)
	})
	if err != nil {
		c.clientError(err)
		return
	}
	out := map[string]any{"access_token": token, "token_type": "Bearer", "expires_in": lifetime, "scope": a.Scope}
	if externalID != "" {
		out["sid"] = externalID
	}
	_ = json.NewEncoder(c.w).Encode(out)
}

func oauthUserInfo(c *request) {
	kind, token, ok := strings.Cut(c.r.Header.Get("Authorization"), " ")
	if !ok || len(c.r.Header.Values("Authorization")) != 1 || !strings.EqualFold(kind, "Bearer") || len(token) != 43 || c.r.URL.RawQuery != "" {
		oauthError(c, 401, "invalid_token")
		return
	}
	grant, err := c.s.externalGrant(c.ctx(), c.s.db, identity.Digest(token))
	if err == nil {
		var v identity.Session
		v, err = c.s.auth.LookupSession(c.ctx(), c.s.db, grant.User, grant.Session)
		if err == nil {
			err = checkLoginSession(c, c.s.db, v)
		}
	}
	if err != nil {
		c.w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
		oauthError(c, 401, "invalid_token")
		return
	}
	if err = c.prepareAppLimits(); err == nil {
		err = c.chargeApplication(nil, grant.Client, grant.User)
	}
	if err != nil {
		c.clientError(err)
		return
	}
	_ = json.NewEncoder(c.w).Encode(grant.profile(c.s.auth.Secret))
}

func oauthRevoke(c *request) {
	form, id, secret, ok := c.clientForm()
	if !ok {
		c.clientError(invalidClient)
		return
	}
	if form.Get("token") == "" {
		oauthError(c, 400, "invalid_request")
		return
	}
	err := storage.Write(c.ctx(), c.s.db, func(tx *sql.Tx) error {
		if _, err := c.oauthClient(tx, id, secret); err != nil {
			return err
		}
		_, err := tx.ExecContext(c.ctx(), "DELETE FROM kit_fed_external WHERE client_id=? AND token_hash=?", id, identity.Digest(form.Get("token")))
		return err
	})
	if err != nil {
		c.clientError(err)
		return
	}
	c.w.WriteHeader(http.StatusOK)
}
