package platform

import (
	"crypto/hmac"
	"database/sql"
	"errors"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/pquerna/otp/totp"
)

var factorRequired = fail(403, "otp_required", "请输入验证器当前的六位动态口令或一次性恢复码")

func setupFactor(c *request, _ p.Empty) (p.FactorSetup, error) {
	if err := c.confirmedLogin(); err != nil {
		return p.FactorSetup{}, err
	}
	if err := c.limit("factor:setup:"+c.login.UserID, 5, 300); err != nil {
		return p.FactorSetup{}, err
	}
	key, err := totp.Generate(totp.GenerateOpts{Issuer: "YiSurKit" + c.s.cfg.BasePath, AccountName: c.login.UserID})
	if err != nil {
		return p.FactorSetup{}, err
	}
	sealed, err := c.s.federation().keys.Seal(c.login.UserID, key.Secret())
	if err != nil {
		return p.FactorSetup{}, err
	}
	out := p.FactorSetup{URI: key.URL(), Secret: key.Secret(), Recovery: random(32), ExpiresAt: c.now() + 300}
	return mutate(c, nil, c.login.UserID, func(tx *sql.Tx) (p.FactorSetup, error) {
		if _, err := tx.ExecContext(c.ctx(), "DELETE FROM kit_fed_mfa WHERE user_id=? AND confirmed=0", c.login.UserID); err != nil {
			return p.FactorSetup{}, err
		}
		err := revisionUpdated(tx.ExecContext(c.ctx(), `INSERT INTO kit_fed_mfa(user_id,seed,confirmed,owner_session,expires_at,last_step,recovery_hash)
            VALUES(?,?,0,?,?,-1,?)`, c.login.UserID, sealed, c.login.ID, out.ExpiresAt, identity.Digest(out.Recovery)))
		return out, err
	})
}

func changeFactor(c *request, in p.OAuthFactor) (p.Empty, error) {
	if err := c.confirmedLogin(); err != nil {
		return p.Empty{}, err
	}
	return mutate(c, nil, c.login.UserID, func(tx *sql.Tx) (p.Empty, error) {
		enable := c.op.Name == "EnableFactor"
		if err := c.verifyFactor(tx, c.login.UserID, in.OTP, enable); err != nil {
			return p.Empty{}, err
		}
		var err error
		if enable {
			err = identity.Updated(tx.ExecContext(c.ctx(), `UPDATE kit_fed_mfa SET confirmed=1,owner_session='',expires_at=0 WHERE user_id=? AND confirmed=0 AND owner_session=?`, c.login.UserID, c.login.ID))
		} else {
			err = identity.Updated(tx.ExecContext(c.ctx(), "DELETE FROM kit_fed_mfa WHERE user_id=? AND confirmed=1", c.login.UserID))
		}
		if err != nil {
			return p.Empty{}, err
		}
		return p.Empty{}, c.revokeOtherSessions(tx, c.login.UserID, c.login.ID)
	})
}

// 每个时间片只能使用一次，接受设备时钟前后各一个时间片的偏差。
// 恢复码需要先通过主认证，消费时同时撤销旧会话并解除验证器。
func (c *request) verifyFactor(tx *sql.Tx, uid, code string, setup bool) error {
	var sealed, owner, recovery, method string
	var expires, last int64
	var active bool
	err := tx.QueryRowContext(c.ctx(), `SELECT seed,owner_session,confirmed,expires_at,last_step,recovery_hash,factor_type FROM kit_fed_mfa WHERE user_id=?`+lockRow(c.s.db), uid).Scan(&sealed, &owner, &active, &expires, &last, &recovery, &method)
	if errors.Is(err, sql.ErrNoRows) {
		if setup {
			return factorRequired
		}
		return nil
	}
	if err != nil {
		return err
	}
	if setup {
		if active || owner != c.login.ID || expires <= c.now() {
			return factorRequired
		}
	} else if !active {
		return nil
	}
	if code != "" {
		if err = c.limit("factor:"+uid, 8, 300); err != nil {
			return err
		}
	}
	if active && len(code) == 43 && c.op.Name != "DisableFactor" && hmac.Equal([]byte(identity.Digest(code)), []byte(recovery)) {
		if err = identity.Updated(tx.ExecContext(c.ctx(), "DELETE FROM kit_fed_mfa WHERE user_id=? AND recovery_hash=?", uid, recovery)); err != nil {
			return err
		}
		if err = c.revokeOtherSessions(tx, uid, ""); err != nil {
			return err
		}
		return identity.Audit(c.ctx(), tx, uid, "mfa.recover", uid, c.id, c.now())
	}
	if method == "sms" || method == "email" {
		return c.verifyContactFactor(tx, uid, method, sealed, code, setup)
	}
	if len(code) != 6 {
		if !setup && code == "" {
			_ = c.verificationCookie(verificationIntent{})
		}
		return factorRequired
	}
	seed, err := c.s.federation().keys.Open(uid, sealed)
	if err != nil {
		return err
	}
	now := c.now() / 30
	for _, step := range []int64{now, now - 1, now + 1} {
		if step <= last {
			continue
		}
		expected, err := totp.GenerateCode(seed, time.Unix(step*30, 0))
		if err != nil {
			return err
		}
		if hmac.Equal([]byte(expected), []byte(code)) {
			return identity.Updated(tx.ExecContext(c.ctx(), "UPDATE kit_fed_mfa SET last_step=? WHERE user_id=? AND last_step=?", step, uid, last))
		}
	}
	return factorRequired
}
