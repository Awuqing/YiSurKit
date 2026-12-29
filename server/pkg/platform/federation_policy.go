package platform

import (
	"context"
	"database/sql"
	"errors"
	"net/netip"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
	"golang.org/x/crypto/bcrypt"
)

const managementIPSchema = `
ALTER TABLE kit_fed_policy ADD COLUMN admin_allow VARCHAR(2048) NOT NULL DEFAULT '';
ALTER TABLE kit_fed_policy ADD COLUMN admin_deny VARCHAR(2048) NOT NULL DEFAULT '';
`

func (c *request) checkSessionIP(db reader, policy p.LoginPolicy, v identity.Session) error {
	if !permittedIP(policy, c.ip) {
		return denied
	}
	if permittedIP(p.LoginPolicy{Allow: policy.AdminAllow, Deny: policy.AdminDeny}, c.ip) {
		return nil
	}
	if v.Owner || c.op.Permission == "owner" {
		return denied
	}
	var admin bool
	if err := db.QueryRowContext(c.ctx(), `SELECT EXISTS(SELECT 1 FROM kit_accounts WHERE id=? AND "role"='admin')`, v.UserID).Scan(&admin); err != nil {
		return err
	}
	if admin {
		return denied
	}
	return nil
}

func (c *request) loginPolicy(db reader) (p.LoginPolicy, error) {
	var policy p.LoginPolicy
	err := db.QueryRowContext(c.ctx(), `SELECT max_sessions,idle_minutes,allow_list,deny_list,min_length,password_kinds,password_days,history_size,revision,admin_allow,admin_deny FROM kit_fed_policy WHERE id=1`).
		Scan(&policy.Sessions, &policy.IdleMinutes, &policy.Allow, &policy.Deny, &policy.PasswordLength, &policy.PasswordKinds, &policy.PasswordDays, &policy.PasswordHistory, &policy.Revision, &policy.AdminAllow, &policy.AdminDeny)
	return policy, err
}
func getLoginPolicy(c *request, _ p.Empty) (p.LoginPolicy, error) { return c.loginPolicy(c.s.db) }

func (c *request) checkLoginIP() error {
	if c.s.federation() == nil {
		return nil
	}
	policy, err := c.loginPolicy(c.s.db)
	if err != nil {
		return err
	}
	if !permittedIP(policy, c.ip) {
		return denied
	}
	return nil
}

func permittedIP(policy p.LoginPolicy, client string) bool {
	if policy.Allow == "" && policy.Deny == "" {
		return true
	}
	ip, err := netip.ParseAddr(client)
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	allowed := strings.TrimSpace(policy.Allow) == ""
	for i, list := range []string{policy.Allow, policy.Deny} {
		for _, value := range strings.Fields(strings.ReplaceAll(list, ",", " ")) {
			prefix, err := netip.ParsePrefix(value)
			if err != nil {
				addr, err := netip.ParseAddr(value)
				if err != nil {
					return false
				}
				addr = addr.Unmap()
				prefix = netip.PrefixFrom(addr, addr.BitLen())
			}
			if prefix.Contains(ip) {
				if i == 1 {
					return false
				}
				allowed = true
			}
		}
	}
	return allowed
}

func saveLoginPolicy(c *request, in p.LoginPolicy) (p.LoginPolicy, error) {
	if err := c.confirmedLogin(); err != nil {
		return p.LoginPolicy{}, err
	}
	if in.Sessions < 1 || in.Sessions > 10 || in.IdleMinutes < 0 || in.IdleMinutes > 480 || in.PasswordLength < 12 || in.PasswordLength > 64 ||
		in.PasswordHistory < 0 || in.PasswordHistory > 5 || in.PasswordKinds < 1 || in.PasswordKinds > 4 || in.PasswordDays < 0 || in.PasswordDays > 365 || len(in.Allow) > 2048 || len(in.Deny) > 2048 ||
		len(in.AdminAllow) > 2048 || len(in.AdminDeny) > 2048 || !permittedIP(in, c.ip) || !permittedIP(p.LoginPolicy{Allow: in.AdminAllow, Deny: in.AdminDeny}, c.ip) {
		return p.LoginPolicy{}, fail(400, "invalid_policy", "请检查登录策略，当前访问地址必须可用")
	}
	return mutate(c, nil, "login", func(tx *sql.Tx) (p.LoginPolicy, error) {
		err := identity.Updated(tx.ExecContext(c.ctx(), `UPDATE kit_fed_policy SET max_sessions=?,idle_minutes=?,allow_list=?,deny_list=?,min_length=?,password_kinds=?,password_days=?,history_size=?,admin_allow=?,admin_deny=?,revision=revision+1 WHERE id=1 AND revision=?`,
			in.Sessions, in.IdleMinutes, in.Allow, in.Deny, in.PasswordLength, in.PasswordKinds, in.PasswordDays, in.PasswordHistory, in.AdminAllow, in.AdminDeny, in.Revision))
		if err != nil {
			return p.LoginPolicy{}, err
		}
		// 收紧设备上限同步作用于存量会话，保留每人最新的几台。
		_, err = tx.ExecContext(c.ctx(), `DELETE FROM sessions WHERE id IN (SELECT id FROM
            (SELECT id,ROW_NUMBER() OVER(PARTITION BY user_id ORDER BY created_at DESC,rowid DESC) AS rn FROM sessions) ranked WHERE rn>?)`, in.Sessions)
		in.Revision++
		return in, err
	})
}

func checkLoginSession(c *request, db reader, v identity.Session) error {
	policy, err := c.loginPolicy(db)
	if err != nil {
		return err
	}
	if err = c.checkSessionIP(db, policy, v); err != nil {
		return err
	}
	now := c.now()
	if policy.IdleMinutes > 0 && now-v.LastSeen >= int64(policy.IdleMinutes)*60 {
		if db == c.s.db {
			_, _ = c.s.db.ExecContext(c.ctx(), "DELETE FROM sessions WHERE id=? AND last_seen=?", v.ID, v.LastSeen)
		}
		return unauthorized
	}
	// 后台轮询会话信息不算人工活动。
	if !c.isBearer && (c.r.Method != "GET" || c.op.Name == "OAuthLinks") {
		var until int64
		if err = db.QueryRowContext(c.ctx(), "SELECT coalesce((SELECT verified_until FROM kit_fed_devices WHERE session_id=?),0)", v.ID).Scan(&until); err != nil {
			return err
		}
		c.r = c.r.WithContext(context.WithValue(c.ctx(), recentVerification{}, until))
	}
	if db == c.s.db && c.op.Name != "Session" && c.op.Name != "NoticeCount" && c.op.Name != "SiteFeatures" && !IsStream(c.r) && c.op.Name != "OAuthUserInfo" && now-v.LastSeen >= 30 {
		_, err = c.s.db.ExecContext(c.ctx(), "UPDATE sessions SET last_seen=? WHERE id=? AND last_seen<?", now, v.ID, now)
	}
	return err
}

func (c *request) loginChecks(otp string) identity.LoginChecks {
	if c.s.federation() == nil {
		// 关停插件不应把已经启用的二次验证降级为单因素登录。
		return identity.LoginChecks{Before: func(tx *sql.Tx, uid string) error {
			var installed bool
			const migration = "SELECT EXISTS(SELECT 1 FROM kit_migrations WHERE module='kit.federation')"
			query := migration
			if storage.DialectFor(c.s.db) == storage.SQLite {
				query = "SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='kit_fed_mfa')"
			}
			if err := tx.QueryRowContext(c.ctx(), query).Scan(&installed); err != nil || !installed {
				return err
			}
			var active bool
			if err := tx.QueryRowContext(c.ctx(), "SELECT EXISTS(SELECT 1 FROM kit_fed_mfa WHERE user_id=? AND confirmed=1)", uid).Scan(&active); err != nil {
				return err
			}
			if active {
				return fail(403, "factor_unavailable", "此账号要求二次验证，请联系管理员启用统一认证")
			}
			var guarded bool
			if err := tx.QueryRowContext(c.ctx(), "SELECT EXISTS(SELECT 1 FROM kit_migrations WHERE module='kit.federation' AND version=4)").Scan(&guarded); err != nil {
				return err
			}
			if guarded {
				return c.checkPasswordGuard(tx, uid)
			}
			return nil
		}}
	}
	var policy p.LoginPolicy
	return identity.LoginChecks{
		Before: func(tx *sql.Tx, uid string) error {
			var err error
			policy, err = c.loginPolicy(tx)
			if err != nil {
				return err
			}
			if !permittedIP(policy, c.ip) {
				return denied
			}
			if err := c.checkPasswordGuard(tx, uid); err != nil {
				return err
			}
			return c.verifyFactor(tx, uid, otp, false)
		},
		After: func(tx *sql.Tx, v identity.Session) error {
			if err := c.checkSessionIP(tx, policy, v); err != nil {
				return err
			}
			if err := c.rememberBrowser(tx, v); err != nil {
				return err
			}
			var until int64
			if c.ctx().Value(verifiedLoginFactor{}) == true {
				until = c.now() + 300
			}
			if _, err := tx.ExecContext(c.ctx(), "INSERT INTO kit_fed_devices(session_id,ip,verified_until) VALUES(?,?,?)", v.ID, c.ip, until); err != nil {
				return err
			}
			if policy.Sessions >= 10 {
				return nil
			}
			_, err := tx.ExecContext(c.ctx(), `DELETE FROM sessions WHERE user_id=? AND rowid NOT IN
                (SELECT seq FROM (SELECT rowid AS seq FROM sessions WHERE user_id=? ORDER BY created_at DESC,rowid DESC LIMIT ?) AS recent)`, v.UserID, v.UserID, policy.Sessions)
			return err
		},
	}
}

func (c *request) passwordFresh(tx *sql.Tx, uid string) error {
	if c.s.federation() == nil {
		return nil
	}
	policy, err := c.loginPolicy(tx)
	if err != nil || policy.PasswordDays == 0 {
		return err
	}
	var changed int64
	err = tx.QueryRowContext(c.ctx(), "SELECT coalesce(max(changed_at),0) FROM kit_fed_passwords WHERE user_id=?", uid).Scan(&changed)
	if err == nil && changed+int64(policy.PasswordDays)*86400 <= c.now() {
		return fail(403, "password_expired", "密码已过期，请用已验证的手机号或邮箱重置")
	}
	return err
}

func (c *request) passwordChange(tx *sql.Tx, uid, plain string, hash []byte) error {
	if c.s.federation() == nil {
		return nil
	}
	policy, err := c.loginPolicy(tx)
	if err != nil {
		return err
	}
	if utf8.RuneCountInString(plain) < policy.PasswordLength {
		return fail(400, "password_length", "密码未达到站点设定的最小长度")
	}
	kinds := map[int]bool{}
	for _, ch := range plain {
		switch {
		case unicode.IsUpper(ch):
			kinds[1] = true
		case unicode.IsLetter(ch):
			kinds[2] = true
		case unicode.IsDigit(ch):
			kinds[3] = true
		case !unicode.IsSpace(ch):
			kinds[4] = true
		}
	}
	if len(kinds) < policy.PasswordKinds {
		return fail(400, "password_complexity", "请按站点要求组合大写字母、其他字母、数字和符号")
	}
	var revision int64
	if err = tx.QueryRowContext(c.ctx(), "SELECT coalesce(max(revision),0) FROM kit_fed_passwords WHERE user_id=?", uid).Scan(&revision); err != nil {
		return err
	}
	if policy.PasswordHistory > 0 {
		hashes, err := storage.List(c.ctx(), tx, "SELECT password_hash FROM kit_fed_passwords WHERE user_id=? ORDER BY revision DESC LIMIT ?", []any{uid, policy.PasswordHistory},
			func(row scanner) ([]byte, error) { var b []byte; err := row.Scan(&b); return b, err })
		if err != nil {
			return err
		}
		if revision == 0 {
			var before []byte
			if err = tx.QueryRowContext(c.ctx(), "SELECT password FROM kit_profiles WHERE user_id=?", uid).Scan(&before); err != nil {
				return err
			}
			if len(before) > 0 {
				hashes = append(hashes, before)
				// 首次启用密码历史时也保留升级前的密码摘要。
				if policy.PasswordHistory > 1 {
					if _, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_fed_passwords(user_id,revision,password_hash,changed_at) VALUES(?,1,?,0)", uid, string(before)); err != nil {
						return err
					}
					revision = 1
				}
			}
		}
		for _, prev := range hashes {
			if bcrypt.CompareHashAndPassword(prev, []byte(plain)) == nil {
				return fail(400, "password_reused", "请勿重复使用最近的密码")
			}
		}
	} else if c.op.Name == "RecoverPassword" {
		// 即使站点未启用历史密码限制，强制改密也必须设置不同的新密码。
		var previous []byte
		err = tx.QueryRowContext(c.ctx(), "SELECT p.password FROM kit_profiles p JOIN kit_fed_password_guard g ON p.user_id=g.user_id WHERE p.user_id=? AND g.required_at>0", uid).Scan(&previous)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if len(previous) != 0 && bcrypt.CompareHashAndPassword(previous, []byte(plain)) == nil {
			return fail(400, "password_reused", "请设置与原密码不同的新密码")
		}
	}
	if _, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_fed_passwords(user_id,revision,password_hash,changed_at) VALUES(?,?,?,?)", uid, revision+1, string(hash), c.now()); err != nil {
		return err
	}
	if _, err = tx.ExecContext(c.ctx(), "DELETE FROM kit_fed_passwords WHERE user_id=? AND revision<=?", uid, revision+1-int64(max(policy.PasswordHistory, 1))); err != nil {
		return err
	}
	_, err = tx.ExecContext(c.ctx(), "DELETE FROM kit_fed_password_guard WHERE user_id=?", uid)
	return err
}

func devices(c *request, in p.Page) (p.SessionDevices, error) {
	policy, err := c.loginPolicy(c.s.db)
	if err != nil {
		return p.SessionDevices{}, err
	}
	q := `SELECT s.id,s.user_id,u.display_name,s.client,coalesce(m.method,'sms'),coalesce(d.ip,''),s.created_at,s.last_seen,s.expires_at
        FROM sessions s JOIN users u ON u.id=s.user_id LEFT JOIN kit_methods m ON m.session_id=s.id
        LEFT JOIN kit_fed_devices d ON d.session_id=s.id WHERE s.expires_at>?`
	args := []any{c.now()}
	if policy.IdleMinutes > 0 {
		q += " AND s.last_seen>?"
		args = append(args, c.now()-int64(policy.IdleMinutes)*60)
	}
	if c.op.Name == "SessionDevices" {
		q += " AND s.user_id=?"
		args = append(args, c.login.UserID)
	}
	items, total, err := page(c, in, q+" ORDER BY s.last_seen DESC,s.rowid DESC", args, func(row scanner) (p.SessionDevice, error) {
		var d p.SessionDevice
		err := row.Scan(&d.ID, &d.UserID, &d.Name, &d.Client, &d.Method, &d.IP, &d.CreatedAt, &d.LastSeen, &d.ExpiresAt)
		d.Current = d.ID == c.login.ID
		return d, err
	})
	return p.SessionDevices{Items: items, Total: total}, err
}

func revokeDevice(c *request, _ p.Empty) (p.Empty, error) {
	target := c.path("id")
	if c.op.Name == "ForceLogout" {
		if err := c.confirmedLogin(); err != nil {
			return p.Empty{}, err
		}
	}
	out, err := mutate(c, nil, target, func(tx *sql.Tx) (p.Empty, error) {
		if c.op.Name == "LogoutAll" {
			_, err := tx.ExecContext(c.ctx(), "DELETE FROM sessions WHERE user_id=?", c.login.UserID)
			return p.Empty{}, err
		}
		q := "DELETE FROM sessions WHERE id=?"
		args := []any{target}
		if c.op.Name != "ForceLogout" {
			q += " AND user_id=?"
			args = append(args, c.login.UserID)
		}
		return p.Empty{}, identity.Updated(tx.ExecContext(c.ctx(), q, args...))
	})
	if err == nil && !c.isBearer && (target == c.login.ID || c.op.Name == "LogoutAll") {
		c.cookie("", -1)
	}
	return out, err
}
