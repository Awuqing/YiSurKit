package platform

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"golang.org/x/crypto/bcrypt"
)

func (c *request) revokeOtherSessions(tx *sql.Tx, uid, keep string) error {
	if _, err := tx.ExecContext(c.ctx(), "DELETE FROM sessions WHERE user_id=? AND id<>?", uid, keep); err != nil {
		return err
	}
	if _, err := tx.ExecContext(c.ctx(), "UPDATE kit_fed_browsers SET trusted_until=0 WHERE user_id=?", uid); err != nil {
		return err
	}
	if keep == "" {
		return nil
	}
	return c.revokeSessionAccess(tx, keep)
}

func enrollAccount(c *request, in p.AccountEnrollment) (p.Session, error) {
	if err := c.checkLoginIP(); err != nil {
		return p.Session{}, err
	}
	register := c.op.Name == "RegisterAccount"
	account := strings.ToLower(strings.TrimSpace(in.Account))
	if register && !accountName.MatchString(account) || !register && account != "" || len(in.Password) > 72 || utf8.RuneCountInString(in.Password) < 12 || strings.TrimSpace(in.Password) == "" {
		return p.Session{}, bad("account/password")
	}
	if (in.Email == "") == (in.Phone == "") || in.Phone != "" && !identity.ValidPhone(in.Phone) || len(in.Code) != 6 || len(in.ChallengeID) != 22 {
		return p.Session{}, bad("challenge")
	}
	if err := c.limit("enroll:"+c.ip, 16, 300); err != nil {
		return p.Session{}, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
	if err != nil {
		return p.Session{}, err
	}
	method := "email"
	if in.Phone != "" {
		method = "sms"
	}
	c.r = c.r.WithContext(context.WithValue(c.ctx(), primaryVerification{}, method))
	checks := c.loginChecks(in.OTP)
	checks.RegisterOnly, checks.ExistingOnly = register, !register
	after := checks.After
	checks.After = func(tx *sql.Tx, v identity.Session) error {
		if err := after(tx, v); err != nil {
			return err
		}
		uid := v.UserID
		if err := c.s.auth.EnsureProfile(c.ctx(), tx, uid); err != nil {
			return err
		}
		if !register {
			if err := tx.QueryRowContext(c.ctx(), "SELECT account FROM kit_profiles WHERE user_id=?", uid).Scan(&account); err != nil {
				return err
			}
			if account == "" {
				return fail(409, "no_account", "请先以验证码登录，在个人中心设置账号")
			}
		}
		if err := c.passwordChange(tx, uid, in.Password, hash); err != nil {
			return err
		}
		if err := revisionUpdated(tx.ExecContext(c.ctx(), "UPDATE kit_profiles SET account=?,password=? WHERE user_id=?", account, hash, uid)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(c.ctx(), "UPDATE users SET revision=revision+1 WHERE id=?", uid); err != nil {
			return err
		}
		if !register {
			if err := c.revokeOtherSessions(tx, uid, v.ID); err != nil {
				return err
			}
		}
		return c.audit(tx, uid, uid)
	}
	var v identity.Session
	if in.Phone != "" {
		v, err = c.s.auth.LoginChecked(c.ctx(), c.metadata(), in.ChallengeID, in.Phone, in.Code, nil, checks)
		if errors.Is(err, identity.ErrConflict) {
			err = fail(409, "account_exists", "该手机号已注册，请直接登录")
		}
	} else {
		purpose := "recover"
		if register {
			purpose = "register"
		}
		err = c.redeemEmail(p.EmailLogin{Email: in.Email, ChallengeID: in.ChallengeID, Code: in.Code, OTP: in.OTP}, purpose, func(tx *sql.Tx, uid, address string) error {
			if register {
				if c.s.auth.Registration != nil {
					allowed, e := c.s.auth.Registration(c.ctx(), tx)
					if e != nil {
						return e
					}
					if !allowed {
						return identity.ErrClosed
					}
				}
				uid = identity.ID()
				// 邮箱账号没有已验证手机，使用与手机号摘要隔离的内部唯一键。
				phoneKey := identity.MAC(c.s.auth.Secret, "no-phone:"+uid)
				if _, err := tx.ExecContext(c.ctx(), "INSERT INTO users(id,phone_key,masked_phone,display_name,created_at) VALUES(?,?,'',?,?)", uid, phoneKey, account, c.now()); err != nil {
					return err
				}
				if err := revisionUpdated(tx.ExecContext(c.ctx(), "INSERT INTO kit_fed_emails(user_id,address,verified_at) VALUES(?,?,?)", uid, address, c.now())); err != nil {
					return err
				}
				if _, err := tx.ExecContext(c.ctx(), "INSERT INTO kit_profiles(user_id,email) VALUES(?,?)", uid, address); err != nil {
					return err
				}
			}
			var issueErr error
			v, issueErr = c.s.auth.IssueChecked(c.ctx(), tx, c.metadata(), uid, "email", checks)
			return issueErr
		})
		if err != nil {
			c.s.auth.Failed(c.ctx(), c.metadata(), "email")
		}
	}
	if err != nil {
		return p.Session{}, err
	}
	c.token = v.Token
	return c.finishLogin()
}
