package platform

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/notify"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

const userFields = "u.id,u.phone,u.email,u.name,u.unit,u.role,u.disabled,u.revision,u.account,u.created_at,u.phone_key," +
	`coalesce((SELECT name FROM kit_units WHERE "key"=u.unit),''),coalesce((SELECT name FROM kit_roles WHERE "key"=u.role),'')`

func scanUser(r scanner, ownerKey string) (v p.User, err error) {
	var key string
	err = r.Scan(&v.ID, &v.Phone, &v.Email, &v.Name, &v.Unit, &v.Role, &v.Disabled, &v.Revision, &v.Account, &v.CreatedAt, &key, &v.UnitName, &v.RoleName)
	if err == nil && key == ownerKey {
		v.Owner, v.Role, v.Disabled, v.RoleName = true, "admin", false, "管理员"
	}
	return
}
func scanRole(r scanner) (v p.Role, err error) {
	var data string
	if err = r.Scan(&v.Key, &v.Name, &v.Scope, &data, &v.Revision); err == nil {
		err = json.Unmarshal([]byte(data), &v.Permissions)
	}
	return
}
func (c *request) authenticate(db reader) error {
	var v identity.Session
	var err error
	if c.isBearer && strings.HasPrefix(c.token, credentialPrefix) {
		v, err = c.apiSubject(db)
	} else if c.isBearer {
		if c.s.bearer == nil {
			return unauthorized
		}
		v, err = c.s.bearer(c, db, c.token)
	} else {
		v, err = c.s.auth.Lookup(c.ctx(), db, c.token)
	}
	if err != nil {
		return err
	}
	if c.s.checkSession != nil && c.credential == "" {
		if err := c.s.checkSession(c, db, v); err != nil {
			return err
		}
	}
	actor, err := c.s.policy.Load(c.ctx(), db, v)
	if err != nil {
		return err
	}
	actor, _, err = c.s.resolveRoles(c.ctx(), db, actor)
	if err != nil {
		return err
	}
	actor = actor.For(c.op.Permission)
	actor.User.Owner = actor.Owner
	c.actor = actor
	c.login = v
	if !c.moduleOperationAllowed() {
		return denied
	}
	if c.personal && !actor.Allowed("credentials.issue") {
		return denied
	}
	if c.op.Permission != "public" && !c.allowed(c.op.Permission) {
		return denied
	}
	c.session = p.Session{User: actor.User, Role: actor.Role, Owner: actor.Owner, AuthMethod: v.Method, CSRFToken: v.CSRF, ExpiresAt: v.Expires}
	if err := c.siteAccess(db); err != nil {
		return err
	}
	if c.session.Maintenance != "" {
		c.session.Menus = []p.Menu{}
		return nil
	}
	if c.op.Name == "Session" || c.op.Name == "Login" || c.op.Name == "AccountLogin" || c.op.Name == "EmailLogin" || c.op.Name == "DirectoryLogin" || c.op.Name == "OAuthConfirm" || c.op.Name == "RegisterAccount" || c.op.Name == "RecoverPassword" {
		if !c.s.embedded {
			c.session.PolicyVersion, err = c.s.policyVersion(c.ctx(), db)
			if err != nil {
				return err
			}
		}
		c.session.Menus, err = visibleMenus(c.ctx(), db, c.allowed, c.menuActive)
	}
	return err
}
func (c *request) scope() (string, []any) { return c.actor.Scope() }
func (c *request) user(db reader, id string) (p.User, error) {
	where, args := c.scope()
	return scanUser(db.QueryRowContext(c.ctx(), "SELECT "+userFields+" FROM kit_accounts u WHERE "+where+" AND u.id=?", append(args, id)...), c.s.auth.OwnerKey())
}
func (c *request) cookie(value string, age int) {
	http.SetCookie(c.w, &http.Cookie{Name: c.s.cookieName, Value: value, Path: c.s.cfg.BasePath + "/v1", Secure: !c.s.cfg.Local, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: age})
	if browser, ok := c.ctx().Value(browserCookieKey{}).(*http.Cookie); ok && age > 0 {
		http.SetCookie(c.w, browser)
	}
}
func (c *request) metadata() identity.Request {
	return identity.Request{ID: c.id, IP: c.ip, Client: identity.ClientName(c.r.UserAgent())}
}
func handleChallenge(c *request, in p.ChallengeRequest) (p.Challenge, error) {
	if err := c.checkLoginIP(); err != nil {
		return p.Challenge{}, err
	}
	v, err := c.s.auth.Challenge(c.ctx(), in.Phone, c.ip, func(ctx context.Context, id, phone, code string, _ int64) (string, error) {
		if err := c.s.cfg.Senders["sms"].Send(ctx, notify.Message{ID: id, To: phone, Subject: "登录验证码", Body: code}); err != nil {
			return "", fail(503, "sms_unavailable", "验证码发送失败")
		}
		return "", nil
	})
	return p.Challenge{ChallengeID: v.ID, ExpiresAt: v.Expires, LocalCode: v.LocalCode}, err
}
func handleLogin(c *request, in p.LoginRequest) (p.Session, error) {
	if !identity.ValidPhone(in.Phone) || len(in.Code) != 6 || in.ChallengeID == "" {
		return p.Session{}, bad("challenge")
	}
	if err := c.limit("login:"+c.ip, 60, 300); err != nil {
		return p.Session{}, err
	}
	v, err := c.s.auth.LoginChecked(c.ctx(), c.metadata(), in.ChallengeID, in.Phone, in.Code, nil, c.loginChecks(in.OTP))
	if err != nil {
		return p.Session{}, err
	}
	c.token = v.Token
	if err = c.authenticate(c.s.db); err != nil {
		return p.Session{}, err
	}
	c.cookie(c.token, identity.Lifetime)
	return c.session, nil
}
func handleSession(c *request, _ p.Empty) (p.Session, error) { return c.session, nil }
func handleLogout(c *request, _ p.Empty) (p.Empty, error) {
	err := c.s.auth.Revoke(c.ctx(), c.login.UserID, c.login.ID, c.id)
	if err == nil {
		c.cookie("", -1)
	}
	return p.Empty{}, err
}
