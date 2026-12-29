package platform

import (
	"database/sql"
	"errors"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// 同一个账号的用户名、手机和安全邮箱共享失败计数。每个账号最多一行。
const passwordGuardSchema = `
CREATE TABLE kit_fed_password_guard(
 user_id VARCHAR(128) PRIMARY KEY,failures INTEGER NOT NULL,started_at BIGINT NOT NULL,
 locked_until BIGINT NOT NULL,required_at BIGINT NOT NULL,
 FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE);
`

const (
	passwordFailureLimit = 5
	passwordWindow       = 15 * 60
)

var passwordResetRequired = fail(403, "password_reset_required", "请通过找回密码验证原手机号或安全邮箱并设置新密码")

func (c *request) passwordFailure(id string, hash []byte) error {
	if id == "" || c.s.federation() == nil {
		return nil
	}
	return storage.Write(c.ctx(), c.s.db, func(tx *sql.Tx) error {
		// bcrypt 在事务外运行。密码刚被更换或账号已停用时，过时的失败结果不再计入。
		var uid string
		err := tx.QueryRowContext(c.ctx(), "SELECT id FROM users WHERE id=? AND disabled=0"+lockRow(c.s.db), id).Scan(&uid)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var current bool
		if err = tx.QueryRowContext(c.ctx(), "SELECT EXISTS(SELECT 1 FROM kit_profiles WHERE user_id=? AND password=?)", id, hash).Scan(&current); err != nil || !current {
			return err
		}
		var failures int
		var started, locked, required int64
		now := c.now()
		err = tx.QueryRowContext(c.ctx(), "SELECT failures,started_at,locked_until,required_at FROM kit_fed_password_guard WHERE user_id=?"+lockRow(c.s.db), id).Scan(&failures, &started, &locked, &required)
		if errors.Is(err, sql.ErrNoRows) {
			_, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_fed_password_guard(user_id,failures,started_at,locked_until,required_at) VALUES(?,1,?,0,0)", id, now)
			return err
		}
		if err != nil || required > 0 || locked > now {
			return err
		}
		if started+passwordWindow <= now {
			failures, started, locked = 0, now, 0
		}
		failures++
		if failures >= passwordFailureLimit {
			locked = now + passwordWindow
			if err = c.s.inbox(c.ctx(), tx, id, "security", "密码登录已暂时锁定", "15 分钟内连续输错密码，密码登录已暂停 15 分钟。仍可使用已验证的手机或安全邮箱登录。如非本人操作，请立即找回密码并检查在线设备。", ""); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(c.ctx(), "UPDATE kit_fed_password_guard SET failures=?,started_at=?,locked_until=? WHERE user_id=?", failures, started, locked, id)
		return err
	})
}

// 强制改密要求通过原有的找回流程验证身份，所有其他登录渠道都要遵守。
// 即使后来关闭统一认证，也不得跳过已经生效的限制。
func (c *request) checkPasswordGuard(tx *sql.Tx, uid string) error {
	if c.op.Name == "RecoverPassword" {
		return nil
	}
	// 身份校验、失败计数和强制改密都先锁账号，再锁其限制记录。
	if lock := lockRow(c.s.db); lock != "" {
		var id string
		if err := tx.QueryRowContext(c.ctx(), "SELECT id FROM users WHERE id=?"+lock, uid).Scan(&id); err != nil {
			return err
		}
	}
	var required, locked int64
	err := tx.QueryRowContext(c.ctx(), "SELECT required_at,locked_until FROM kit_fed_password_guard WHERE user_id=?"+lockRow(c.s.db), uid).Scan(&required, &locked)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if required > 0 {
		return passwordResetRequired
	}
	if c.op.Name == "AccountLogin" && locked > c.now() {
		return unauthorized
	}
	return nil
}

const passwordAccountFields = `SELECT u.id,u.display_name,p.account,u.revision,
 coalesce((SELECT MAX(h.changed_at) FROM kit_fed_passwords h WHERE h.user_id=u.id),0),
 coalesce(g.locked_until,0),coalesce(g.required_at,0),u.masked_phone<>'',
 EXISTS(SELECT 1 FROM kit_fed_emails e WHERE e.user_id=u.id)
 FROM users u JOIN kit_profiles p ON p.user_id=u.id
 LEFT JOIN kit_fed_password_guard g ON g.user_id=u.id
 WHERE u.disabled=0 AND p.account<>'' AND LENGTH(p.password)>0`

func (c *request) scanPasswordAccount(row scanner) (v p.PasswordAccount, err error) {
	var phone, email bool
	err = row.Scan(&v.ID, &v.Name, &v.Account, &v.Revision, &v.ChangedAt, &v.LockedUntil, &v.RequiredAt, &phone, &email)
	if v.LockedUntil <= c.now() {
		v.LockedUntil = 0
	}
	v.CanReset = v.ID != c.login.UserID && v.RequiredAt == 0 && (phone && (c.s.cfg.Local || c.s.cfg.Senders["sms"] != nil) || email && c.s.emailAvailable())
	return
}

func passwordAccounts(c *request, in p.PasswordAccountQuery) (out p.PasswordAccounts, err error) {
	q := passwordAccountFields
	var args []any
	if term := strings.TrimSpace(in.Keyword); term != "" {
		q += " AND (replace(p.account,?,'')<>p.account OR replace(u.display_name,?,'')<>u.display_name)"
		args = append(args, strings.ToLower(term), term)
	}
	if in.Restricted {
		q += " AND (g.locked_until>? OR g.required_at>0)"
		args = append(args, c.now())
	}
	out.Items, out.Total, err = page(c, in.Page, q+" ORDER BY p.account,u.id", args, c.scanPasswordAccount)
	return
}

func requirePasswordReset(c *request, in p.Revision) (p.Empty, error) {
	id := c.path("id")
	if id == c.login.UserID {
		return p.Empty{}, denied
	}
	return mutate(c, nil, id, func(tx *sql.Tx) (p.Empty, error) {
		if err := c.confirmedLogin(); err != nil {
			return p.Empty{}, err
		}
		// 与短信找回操作按照相同顺序锁定账号。并发完成的改密会改变用户修订号。
		var revision int64
		if err := tx.QueryRowContext(c.ctx(), "SELECT revision FROM users WHERE id=?"+lockRow(c.s.db), id).Scan(&revision); err != nil {
			return p.Empty{}, err
		}
		if revision != in.Revision {
			return p.Empty{}, conflict
		}
		account, err := c.scanPasswordAccount(tx.QueryRowContext(c.ctx(), passwordAccountFields+" AND u.id=?", id))
		if err != nil {
			return p.Empty{}, err
		}
		if !account.CanReset {
			return p.Empty{}, fail(409, "recovery_unavailable", "请先确认账号已有可用的验证方式且未处于待改密状态")
		}
		if _, err = tx.ExecContext(c.ctx(), "DELETE FROM kit_fed_password_guard WHERE user_id=?", id); err != nil {
			return p.Empty{}, err
		}
		if _, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_fed_password_guard(user_id,failures,started_at,locked_until,required_at) VALUES(?,0,0,0,?)", id, c.now()); err != nil {
			return p.Empty{}, err
		}
		if err = identity.Updated(tx.ExecContext(c.ctx(), "UPDATE users SET revision=revision+1 WHERE id=? AND revision=?", id, revision)); err != nil {
			return p.Empty{}, err
		}
		if err = c.revokeOtherSessions(tx, id, ""); err != nil {
			return p.Empty{}, err
		}
		return p.Empty{}, c.s.inbox(c.ctx(), tx, id, "security", "管理员要求重新设置密码", "管理员已撤销旧会话和设备信任，并要求你通过已验证的联系方式重新设置密码。如有疑问，请联系站点管理员。", "")
	})
}
