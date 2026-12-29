package platform

import (
	"crypto/hmac"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/notify"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const enrollmentSchema = `
ALTER TABLE kit_fed_policy ADD COLUMN password_kinds INTEGER NOT NULL DEFAULT 1;
CREATE TABLE kit_fed_emails(
 user_id VARCHAR(128) PRIMARY KEY,address VARCHAR(254) NOT NULL UNIQUE,verified_at BIGINT NOT NULL,
 FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE);
CREATE TABLE kit_fed_codes(
 id VARCHAR(128) PRIMARY KEY,address_hash VARCHAR(128) NOT NULL,purpose VARCHAR(32) NOT NULL,
 recipient VARCHAR(128) NOT NULL,session_id VARCHAR(128) NOT NULL,code_hash VARCHAR(128) NOT NULL,
 attempts INTEGER NOT NULL,used INTEGER NOT NULL,expires_at BIGINT NOT NULL);
CREATE INDEX kit_fed_code_expiry ON kit_fed_codes(expires_at);
CREATE INDEX kit_fed_address ON kit_fed_codes(address_hash,purpose);
CREATE TABLE kit_fed_browsers(
 id VARCHAR(128) PRIMARY KEY,user_id VARCHAR(128) NOT NULL,browser_hash VARCHAR(128) NOT NULL UNIQUE,
 client VARCHAR(128) NOT NULL,ip VARCHAR(64) NOT NULL,last_login BIGINT NOT NULL,trusted_until BIGINT NOT NULL,alert_at BIGINT NOT NULL,
 FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE);
CREATE TABLE kit_fed_origin(
 session_id VARCHAR(128) PRIMARY KEY,browser_id VARCHAR(128) NOT NULL,
 FOREIGN KEY(session_id) REFERENCES sessions(id) ON DELETE CASCADE,
 FOREIGN KEY(browser_id) REFERENCES kit_fed_browsers(id) ON DELETE CASCADE);
`

func (s *Server) emailAvailable() bool { return s.cfg.Local || s.cfg.Senders["email"] != nil }

func normalizedEmail(address string) string {
	v := strings.ToLower(strings.TrimSpace(address))
	if v == "" || !emailOK(v) || strings.ContainsAny(v, "\r\n\x00") {
		return ""
	}
	return v
}

func emailChallenge(c *request, in p.EmailChallenge) (p.Challenge, error) {
	var out p.Challenge
	if err := c.checkLoginIP(); err != nil {
		return out, err
	}
	if !c.s.emailAvailable() {
		return out, fail(503, "mail_unavailable", "尚未配置邮件服务")
	}
	address := normalizedEmail(in.Email)
	if address == "" {
		return out, bad("profile")
	}
	bind := c.op.Name == "VerifyEmailChallenge"
	if bind {
		if !c.actor.Editable("email") {
			return out, denied
		}
		if err := c.confirmedLogin(); err != nil {
			return out, err
		}
		if in.Purpose != "bind" {
			return out, bad("challenge")
		}
	} else if in.Purpose != "login" && in.Purpose != "register" && in.Purpose != "recover" {
		return out, bad("challenge")
	}
	key := identity.MAC(c.s.auth.Secret, "email:"+address)
	if err := c.limit("email:ip:"+c.ip, 60, 3600); err != nil {
		return out, err
	}
	if err := c.limit("email:hour:"+key, 10, 3600); err != nil {
		return out, err
	}
	id, expires := identity.ID(), c.now()+300
	number, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return out, err
	}
	code := fmt.Sprintf("%06d", number)
	hash := identity.MAC(c.s.auth.Secret, "email-code:"+id+":"+code)
	err = storage.Write(c.ctx(), c.s.db, func(tx *sql.Tx) error {
		if err := c.s.lockSystem(c.ctx(), tx); err != nil {
			return err
		}
		var uid, sid string
		if bind {
			if err := c.authenticate(tx); err != nil {
				return err
			}
			if !c.actor.Editable("email") {
				return denied
			}
			if err := c.confirmedLogin(); err != nil {
				return err
			}
			uid, sid = c.login.UserID, c.login.ID
		} else if in.Purpose != "register" {
			err := tx.QueryRowContext(c.ctx(), "SELECT user_id FROM kit_fed_emails WHERE address=?", address).Scan(&uid)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		var limited bool
		if err := tx.QueryRowContext(c.ctx(), "SELECT EXISTS(SELECT 1 FROM kit_fed_codes WHERE address_hash=? AND expires_at>?)", key, expires-60).Scan(&limited); err != nil {
			return err
		}
		if limited {
			return identity.ErrLimited
		}
		if _, err := tx.ExecContext(c.ctx(), "DELETE FROM kit_fed_codes WHERE expires_at<=? OR (address_hash=? AND purpose=?)", c.now(), key, in.Purpose); err != nil {
			return err
		}
		_, err := tx.ExecContext(c.ctx(), `INSERT INTO kit_fed_codes(id,address_hash,purpose,recipient,session_id,code_hash,attempts,used,expires_at) VALUES(?,?,?,?,?,'',0,0,?)`, id, key, in.Purpose, uid, sid, expires)
		return err
	})
	if err != nil {
		return out, err
	}
	// 无论是否已有账号，都使用同一响应。只在渠道送达后激活挑战。
	if c.s.cfg.Local {
		out.LocalCode = code
	} else {
		label := map[string]string{"login": "登录", "bind": "绑定安全邮箱", "register": "注册", "recover": "重置密码"}[in.Purpose]
		err = c.s.cfg.Senders["email"].Send(c.ctx(), notify.Message{ID: id, To: address, Subject: "YiSurKit " + label + "验证码", Body: "你的" + label + "验证码为 " + code + "，5 分钟内有效。请勿转发。"})
		if err != nil {
			return p.Challenge{}, fail(503, "mail_unavailable", "验证码发送失败")
		}
	}
	if err = identity.Updated(c.s.db.ExecContext(c.ctx(), "UPDATE kit_fed_codes SET code_hash=? WHERE id=? AND expires_at>?", hash, id, c.now())); err != nil {
		return p.Challenge{}, err
	}
	out.ChallengeID, out.ExpiresAt = id, expires
	return out, nil
}

// 身份来自专门的已验证邮箱表，不能通过修改个人资料重新指定登录或找回目标。
func (c *request) redeemEmail(in p.EmailLogin, purpose string, apply func(*sql.Tx, string, string) error) error {
	address := normalizedEmail(in.Email)
	if address == "" || len(in.Code) != 6 || len(in.ChallengeID) != 22 {
		return bad("challenge")
	}
	if err := c.checkLoginIP(); err != nil {
		return err
	}
	if err := c.limit("email:verify:"+c.ip, 60, 300); err != nil {
		return err
	}
	key := identity.MAC(c.s.auth.Secret, "email:"+address)
	var denial error
	err := storage.Write(c.ctx(), c.s.db, func(tx *sql.Tx) error {
		if err := c.s.lockSystem(c.ctx(), tx); err != nil {
			return err
		}
		var hash, uid, sid string
		err := tx.QueryRowContext(c.ctx(), `SELECT code_hash,recipient,session_id FROM kit_fed_codes WHERE id=? AND address_hash=? AND purpose=?
            AND used=0 AND attempts<5 AND expires_at>?`+lockRow(c.s.db), in.ChallengeID, key, purpose, c.now()).Scan(&hash, &uid, &sid)
		if errors.Is(err, sql.ErrNoRows) {
			return identity.ErrCode
		}
		if err != nil {
			return err
		}
		if !hmac.Equal([]byte(hash), []byte(identity.MAC(c.s.auth.Secret, "email-code:"+in.ChallengeID+":"+in.Code))) {
			denial = identity.ErrCode
			_, err = tx.ExecContext(c.ctx(), "UPDATE kit_fed_codes SET attempts=attempts+1 WHERE id=?", in.ChallengeID)
			return err
		}
		if err = identity.Updated(tx.ExecContext(c.ctx(), "UPDATE kit_fed_codes SET used=1 WHERE id=? AND used=0", in.ChallengeID)); err != nil {
			return err
		}
		switch purpose {
		case "bind":
			if err := c.authenticate(tx); err != nil {
				return err
			}
			if uid != c.login.UserID || sid != c.login.ID || !c.actor.Editable("email") {
				return denied
			}
			if err := c.confirmedLogin(); err != nil {
				return err
			}
		case "login", "recover":
			var valid bool
			if err = tx.QueryRowContext(c.ctx(), "SELECT EXISTS(SELECT 1 FROM kit_fed_emails WHERE address=? AND user_id=?)", address, uid).Scan(&valid); err != nil {
				return err
			}
			if !valid {
				denial = identity.ErrCode
				return nil
			}
		}
		return apply(tx, uid, address)
	})
	if err != nil {
		return err
	}
	return denial
}

func verifyEmail(c *request, in p.EmailLogin) (p.Empty, error) {
	err := c.redeemEmail(in, "bind", func(tx *sql.Tx, uid, address string) error {
		var protected bool
		if err := tx.QueryRowContext(c.ctx(), "SELECT EXISTS(SELECT 1 FROM kit_fed_mfa WHERE user_id=? AND factor_type='email' AND (confirmed=1 OR expires_at>?))", uid, c.now()).Scan(&protected); err != nil {
			return err
		}
		if protected {
			return fail(409, "email_factor_active", "请先停用邮箱二次验证，再更换安全邮箱")
		}
		if err := c.s.auth.EnsureProfile(c.ctx(), tx, uid); err != nil {
			return err
		}
		if _, err := tx.ExecContext(c.ctx(), "DELETE FROM kit_fed_emails WHERE user_id=?", uid); err != nil {
			return err
		}
		if err := revisionUpdated(tx.ExecContext(c.ctx(), "INSERT INTO kit_fed_emails(user_id,address,verified_at) VALUES(?,?,?)", uid, address, c.now())); err != nil {
			return err
		}
		if _, err := tx.ExecContext(c.ctx(), "UPDATE kit_profiles SET email=? WHERE user_id=?", address, uid); err != nil {
			return err
		}
		if _, err := tx.ExecContext(c.ctx(), "UPDATE users SET revision=revision+1 WHERE id=?", uid); err != nil {
			return err
		}
		if err := c.revokeOtherSessions(tx, uid, c.login.ID); err != nil {
			return err
		}
		return c.audit(tx, uid, uid)
	})
	return p.Empty{}, err
}

func emailLogin(c *request, in p.EmailLogin) (p.Session, error) {
	err := c.redeemEmail(in, "login", func(tx *sql.Tx, uid, _ string) error {
		return c.startSession(tx, uid, "email", in.OTP)
	})
	if err != nil {
		c.s.auth.Failed(c.ctx(), c.metadata(), "email")
		return p.Session{}, err
	}
	return c.finishLogin()
}

func (c *request) finishLogin() (p.Session, error) {
	if err := c.authenticate(c.s.db); err != nil {
		return p.Session{}, err
	}
	c.cookie(c.token, identity.Lifetime)
	return c.session, nil
}
