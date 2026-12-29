package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/access"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func init() {
	registerModule(moduleSpec{Key: "apikeys", Title: "访问凭据", Description: "创建程序访问凭据，管理可调用的接口和有效期", Permissions: []p.Permission{{Key: "credentials.issue", Name: "管理个人访问凭据"}}, Menus: []p.Menu{moduleMenu("apikeys", "kit_security", "访问凭据", "API credentials", "credentials.issue", 40)},
		Routes: []route{
			endpoint("ServiceAccounts", "GET", "/access/services", "owner", "查看服务账号", serviceAccounts),
			endpoint("CreateService", "POST", "/access/services", "owner", "创建不能交互登录的服务账号", createService),
			endpoint("CredentialScopes", "GET", "/access/scopes", "credentials.issue", "列出主体可授权的接口", credentialScopes),
			endpoint("Credentials", "GET", "/access/credentials", "credentials.issue", "查看凭据范围与用量", credentials),
			endpoint("CreateCredential", "POST", "/access/credentials", "credentials.issue", "签发访问凭据，仅返回一次", createCredential),
			endpoint("RotateCredential", "PUT", "/access/credentials/{id}", "credentials.issue", "轮换凭据并立即撤销原值", rotateCredential),
			endpoint("RevokeCredential", "DELETE", "/access/credentials/{id}", "credentials.issue", "撤销凭据", revokeCredential),
		}, Setup: func(ctx context.Context, s *Server) error { return migrateModule(ctx, s, "apikeys", apiSchema) }})
}

const apiSchema = `CREATE TABLE kit_services(
 user_id VARCHAR(128) PRIMARY KEY, created_by VARCHAR(128) NOT NULL,
 FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE
);
CREATE TABLE kit_credentials(
 id VARCHAR(64) PRIMARY KEY,user_id VARCHAR(128) NOT NULL,label VARCHAR(128) NOT NULL,
 token_tag VARCHAR(128) NOT NULL UNIQUE,scope_list TEXT NOT NULL,allow_list TEXT NOT NULL,
 per_minute INTEGER NOT NULL,per_day INTEGER NOT NULL,usage_day BIGINT NOT NULL,used_today INTEGER NOT NULL,
 calls BIGINT NOT NULL,last_used BIGINT NOT NULL,created_at BIGINT NOT NULL,expires_at BIGINT NOT NULL,
 revoked INTEGER NOT NULL,revision BIGINT NOT NULL,
 FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE
);
CREATE INDEX kit_credential_subject ON kit_credentials(user_id,created_at);`
const serviceSelect = `SELECT a.id,a.name,a.role,a.unit,a.disabled,a.revision FROM kit_accounts a JOIN kit_services s ON s.user_id=a.id `

func scanService(r scanner) (v p.ServiceAccount, e error) {
	e = r.Scan(&v.ID, &v.Name, &v.Role, &v.Unit, &v.Disabled, &v.Revision)
	return
}
func serviceAccounts(c *request, _ p.Empty) (out p.ServiceAccounts, err error) {
	out.Items, err = storage.List(c.ctx(), c.s.db, serviceSelect+"ORDER BY a.created_at DESC,a.id", nil, scanService)
	return
}
func createService(c *request, in p.NewServiceAccount) (p.ServiceAccount, error) {
	if err := c.confirmedLogin(); err != nil {
		return p.ServiceAccount{}, err
	}
	if !textOK(in.Name, 80) || !validKey(in.Role) || in.Role == "admin" {
		return p.ServiceAccount{}, bad("service")
	}
	id := identity.ID()
	return mutate(c, nil, id, func(tx *sql.Tx) (p.ServiceAccount, error) {
		var v p.ServiceAccount
		if err := c.s.checkUser(c.ctx(), tx); err != nil {
			return v, err
		}
		var ok bool
		if err := tx.QueryRowContext(c.ctx(), `SELECT EXISTS(SELECT 1 FROM kit_roles WHERE "key"=?) AND (?='' OR EXISTS(SELECT 1 FROM kit_units WHERE "key"=? AND enabled=1))`, in.Role, in.Unit, in.Unit).Scan(&ok); err != nil {
			return v, err
		}
		if !ok {
			return v, bad("role/unit")
		}
		if _, e := tx.ExecContext(c.ctx(), "INSERT INTO users(id,phone_key,masked_phone,display_name,role,created_at) VALUES(?,?,'',?,'user',?)", id, "service/"+id, in.Name, c.now()); e != nil {
			return v, e
		}
		if _, e := tx.ExecContext(c.ctx(), "INSERT INTO kit_profiles(user_id,unit,email,role_key) VALUES(?,nullif(?,''),'',?)", id, in.Unit, in.Role); e != nil {
			return v, e
		}
		if _, e := tx.ExecContext(c.ctx(), "INSERT INTO kit_services(user_id,created_by) VALUES(?,?)", id, c.login.UserID); e != nil {
			return v, e
		}
		return scanService(tx.QueryRowContext(c.ctx(), serviceSelect+"WHERE a.id=?", id))
	})
}

// 只允许明确开放的资源接口。新增管理接口默认不能被程序凭据调用。
func programmatic(op Operation) bool {
	if op.Permission == "owner" || op.Permission == "public" {
		return false
	}
	if strings.HasPrefix(op.Path, "/v1/plugins/") || strings.HasPrefix(op.Name, "generated.") {
		return op.Permission != "session"
	}
	switch op.Name {
	case "Users", "Units", "Files", "Upload", "Download", "Articles", "Article", "SaveArticle", "Tickets", "TicketDetail", "OpenTicket", "UpdateTicket", "DownloadTicketFile":
		return true
	}
	return false
}
func subject(c *request, db reader, id string) (access.Principal, error) {
	if id == "" || id == c.login.UserID {
		return c.actor, nil
	}
	var a access.Principal
	if !c.login.Owner {
		return a, denied
	}
	if _, err := scanService(db.QueryRowContext(c.ctx(), serviceSelect+"WHERE a.id=? AND a.disabled=0", id)); err != nil {
		return a, err
	}
	a, err := c.s.policy.Load(c.ctx(), db, identity.Session{UserID: id})
	if err != nil {
		return a, err
	}
	a, _, err = c.s.resolveRoles(c.ctx(), db, a)
	return a, err
}
func scopesFor(c *request, db reader, id string) (out p.CredentialScopes, err error) {
	a, err := subject(c, db, id)
	if err != nil {
		return
	}
	out.Items = []p.CredentialScope{}
	for _, op := range c.s.catalog() {
		if programmatic(op) && a.Allowed(op.Permission) {
			out.Items = append(out.Items, p.CredentialScope{Name: op.Name, Method: op.Method, Path: op.Path, Summary: op.Summary})
		}
	}
	return
}
func credentialScopes(c *request, in p.CredentialSubject) (p.CredentialScopes, error) {
	return scopesFor(c, c.s.db, in.UserID)
}
func (c *request) credentialView() (string, []any) {
	q := `SELECT k.id,k.user_id,u.display_name,k.label,k.scope_list,k.allow_list,k.per_minute,k.per_day,
 CASE WHEN k.usage_day=? THEN k.used_today ELSE 0 END AS today,k.calls,k.last_used,k.created_at,k.expires_at,k.revoked,k.revision,
 CASE WHEN u.disabled=0 AND (k.user_id=? OR EXISTS(SELECT 1 FROM kit_services s WHERE s.user_id=k.user_id)) THEN 1 ELSE 0 END AS can_rotate
 FROM kit_credentials k JOIN users u ON u.id=k.user_id WHERE 1=1`
	args := []any{c.now() / 86400, c.login.UserID}
	if !c.login.Owner {
		q += " AND k.user_id=?"
		args = append(args, c.login.UserID)
	}
	return q, args
}
func scanCredential(r scanner) (v p.AccessCredential, e error) {
	var list string
	e = r.Scan(&v.ID, &v.UserID, &v.UserName, &v.Name, &list, &v.AllowedIP, &v.PerMinute, &v.PerDay, &v.Today, &v.Calls, &v.LastUsed, &v.CreatedAt, &v.ExpiresAt, &v.Revoked, &v.Revision, &v.CanRotate)
	if e == nil {
		e = json.Unmarshal([]byte(list), &v.Scopes)
	}
	return
}
func credentials(c *request, in p.CredentialQuery) (out p.AccessCredentials, err error) {
	q, args := c.credentialView()
	if in.UserID != "" {
		q += " AND k.user_id=?"
		args = append(args, in.UserID)
	}
	out.Items, out.Total, err = page(c, in.Page, q+" ORDER BY k.created_at DESC,k.id", args, scanCredential)
	return
}
func oneCredential(c *request, db reader, id string) (p.AccessCredential, error) {
	q, args := c.credentialView()
	return scanCredential(db.QueryRowContext(c.ctx(), q+" AND k.id=?", append(args, id)...))
}
func validateCredential(c *request, db reader, v p.NewCredential) error {
	if !textOK(v.Name, 80) || len(v.Scopes) == 0 || len(v.Scopes) > 64 || v.PerMinute < 1 || v.PerMinute > 10000 || v.PerDay < 1 || v.PerDay > 10000000 || v.ExpiresAt <= c.now() || v.ExpiresAt > c.now()+366*86400 || len(v.AllowedIP) > 1024 {
		return bad("credential")
	}
	for _, addr := range strings.Fields(strings.ReplaceAll(v.AllowedIP, ",", " ")) {
		if _, err := netip.ParsePrefix(addr); err != nil {
			if _, err = netip.ParseAddr(addr); err != nil {
				return bad("allowedIp")
			}
		}
	}
	list, err := scopesFor(c, db, v.UserID)
	if err != nil {
		return err
	}
	for _, scope := range v.Scopes {
		if !slices.ContainsFunc(list.Items, func(v p.CredentialScope) bool { return v.Name == scope }) {
			return denied
		}
	}
	return nil
}

const credentialPrefix = "yk1_"

func createCredential(c *request, v p.NewCredential) (p.CredentialSecret, error) {
	if err := c.confirmedLogin(); err != nil {
		return p.CredentialSecret{}, err
	}
	if v.UserID == "" {
		v.UserID = c.login.UserID
	}
	id := identity.ID()
	return mutate(c, nil, id, func(tx *sql.Tx) (out p.CredentialSecret, err error) {
		if err = validateCredential(c, tx, v); err != nil {
			return
		}
		slices.Sort(v.Scopes)
		v.Scopes = slices.Compact(v.Scopes)
		out.Secret = credentialPrefix + random(32)
		_, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_credentials VALUES(?,?,?,?,?,?,?,?,0,0,0,0,?,?,0,1)", id, v.UserID, v.Name, identity.Digest(out.Secret), encoded(v.Scopes), v.AllowedIP, v.PerMinute, v.PerDay, c.now(), v.ExpiresAt)
		if err == nil {
			out.Credential, err = oneCredential(c, tx, id)
		}
		return
	})
}
func rotateCredential(c *request, in p.RotateCredential) (p.CredentialSecret, error) {
	if err := c.confirmedLogin(); err != nil {
		return p.CredentialSecret{}, err
	}
	id := c.path("id")
	return mutate(c, nil, id, func(tx *sql.Tx) (out p.CredentialSecret, err error) {
		v, err := oneCredential(c, tx, id)
		if err != nil {
			return out, err
		}
		if !v.CanRotate {
			return out, denied
		}
		if v.Revoked || v.Revision != in.Revision {
			return out, conflict
		}
		if err = validateCredential(c, tx, p.NewCredential{UserID: v.UserID, Name: v.Name, Scopes: v.Scopes, AllowedIP: v.AllowedIP, PerMinute: v.PerMinute, PerDay: v.PerDay, ExpiresAt: in.ExpiresAt}); err != nil {
			return out, err
		}
		out.Secret = credentialPrefix + random(32)
		if err = identity.Updated(tx.ExecContext(c.ctx(), "UPDATE kit_credentials SET token_tag=?,expires_at=?,revision=revision+1 WHERE id=? AND revision=? AND revoked=0", identity.Digest(out.Secret), in.ExpiresAt, id, in.Revision)); err == nil {
			out.Credential, err = oneCredential(c, tx, id)
		}
		return out, err
	})
}
func revokeCredential(c *request, in p.Revision) (p.Empty, error) {
	if c.isBearer {
		return p.Empty{}, denied
	}
	id := c.path("id")
	return mutate(c, nil, id, func(tx *sql.Tx) (p.Empty, error) {
		if _, err := oneCredential(c, tx, id); err != nil {
			return p.Empty{}, err
		}
		return p.Empty{}, identity.Updated(tx.ExecContext(c.ctx(), "UPDATE kit_credentials SET revoked=1,revision=revision+1 WHERE id=? AND revision=? AND revoked=0", id, in.Revision))
	})
}
func (c *request) apiSubject(db reader) (identity.Session, error) {
	var v identity.Session
	if !c.s.cfg.active["apikeys"] || len(c.token) != len(credentialPrefix)+43 {
		return v, unauthorized
	}
	if !programmatic(c.op) {
		return v, denied
	}
	var raw, addresses string
	var service bool
	var rpm int64
	err := db.QueryRowContext(c.ctx(), `SELECT k.id,k.user_id,k.scope_list,k.allow_list,k.per_minute,k.expires_at,
 EXISTS(SELECT 1 FROM kit_services s WHERE s.user_id=k.user_id), u.phone_key=?
 FROM kit_credentials k JOIN users u ON u.id=k.user_id
 WHERE k.token_tag=? AND k.revoked=0 AND k.expires_at>? AND u.disabled=0`, c.s.auth.OwnerKey(), identity.Digest(c.token), c.now()).Scan(&v.ID, &v.UserID, &raw, &addresses, &rpm, &v.Expires, &service, &v.Owner)
	if errors.Is(err, sql.ErrNoRows) {
		return v, unauthorized
	}
	if err != nil {
		return v, err
	}
	var list []string
	if err = json.Unmarshal([]byte(raw), &list); err != nil {
		return v, err
	}
	if !slices.Contains(list, c.op.Name) || !permittedIP(p.LoginPolicy{Allow: addresses}, c.ip) {
		return v, denied
	}
	if c.s.federation() != nil {
		p, err := c.loginPolicy(db)
		if err != nil {
			return v, err
		}
		if err := c.checkSessionIP(db, p, v); err != nil {
			return v, denied
		}
	}
	c.credential = v.ID
	c.personal = !service
	c.credentialRPM = rpm
	v.Method = "api"
	return v, nil
}
func (c *request) chargeCredential(db quotaWriter) error {
	day := c.now() / 86400
	// 同一数据库内的多个实例共享每天的额度，轮换令牌不会重置计数。
	result, err := db.ExecContext(c.ctx(), `UPDATE kit_credentials SET used_today=CASE WHEN usage_day=? THEN used_today+1 ELSE 1 END,usage_day=?,calls=calls+1,last_used=?
 WHERE id=? AND token_tag=? AND expires_at>? AND revoked=0 AND (usage_day<>? OR used_today<per_day)`, day, day, c.now(), c.credential, identity.Digest(c.token), c.now(), day)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return limited
	}
	return nil
}
