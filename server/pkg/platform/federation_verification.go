package platform

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/notify"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// 旧的验证器记录保持原有密钥格式。邮箱和短信使用按用户和用途隔离的密文。
const deliveryFactorSchema = `
ALTER TABLE kit_fed_mfa ADD COLUMN factor_type VARCHAR(16) NOT NULL DEFAULT 'totp';
ALTER TABLE kit_fed_devices ADD COLUMN verified_until BIGINT NOT NULL DEFAULT 0;
`

const verificationTTL = 180

type recentVerification struct{}
type primaryVerification struct{}
type verifiedLoginFactor struct{}

// 票据仅在主认证通过后签发。一次性验证码只保存带站点密钥及随机编号的摘要。
type verificationIntent struct {
	ID, User, Session, Factor, Method, Purpose, Primary string
	Expires                                             int64
}

func (c *request) primaryMethod() string {
	switch c.op.Name {
	case "Login":
		return "sms"
	case "EmailLogin":
		return "email"
	case "RecoverPassword":
		v, _ := c.ctx().Value(primaryVerification{}).(string)
		return "recover:" + v
	case "DirectoryLogin", "OAuthCallback", "OAuthConfirm":
		return "provider"
	default:
		return c.op.Name
	}
}
func (v verificationIntent) recoveryOnly() bool {
	return v.Primary == v.Method || v.Primary == "recover:"+v.Method
}
func (c *request) verificationCookie(v verificationIntent) error {
	cookie := &http.Cookie{Name: c.s.cookieName + "_verification", Path: c.s.cfg.BasePath + "/v1", MaxAge: -1, HttpOnly: true, Secure: !c.s.cfg.Local, SameSite: http.SameSiteStrictMode}
	if v.ID != "" {
		value, err := c.s.federation().keys.Seal("verification-intent", encoded(v))
		if err != nil {
			return err
		}
		cookie.Value, cookie.MaxAge = value, verificationTTL
	}
	http.SetCookie(c.w, cookie)
	return nil
}
func (c *request) verificationIntent() (v verificationIntent, err error) {
	cookies := c.r.CookiesNamed(c.s.cookieName + "_verification")
	if len(cookies) != 1 || len(cookies[0].Value) > 2048 {
		return v, unauthorized
	}
	raw, err := c.s.federation().keys.Open("verification-intent", cookies[0].Value)
	if err != nil || json.Unmarshal([]byte(raw), &v) != nil || v.Expires <= c.now() || v.ID == "" || v.User == "" {
		return verificationIntent{}, unauthorized
	}
	return v, nil
}
func (c *request) newVerification(uid, session, method, purpose, binding string) verificationIntent {
	return verificationIntent{ID: identity.ID(), User: uid, Session: session, Method: method, Purpose: purpose, Factor: identity.Digest(binding), Expires: c.now() + verificationTTL}
}

func loginFactorMethod(c *request, _ p.Empty) (p.VerificationChallenge, error) {
	v, err := c.verificationIntent()
	if err != nil || v.Purpose != "login" {
		return p.VerificationChallenge{Method: "totp"}, nil
	}
	return p.VerificationChallenge{Method: v.Method, RecoveryOnly: v.recoveryOnly(), ExpiresAt: v.Expires}, nil
}

func (c *request) checkContact(db reader, uid, method, phone string) (string, error) {
	if method == "email" {
		var address string
		err := db.QueryRowContext(c.ctx(), "SELECT address FROM kit_fed_emails WHERE user_id=?", uid).Scan(&address)
		if err == nil && c.s.emailAvailable() {
			return address, nil
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return "", err
		}
	} else if method == "sms" && identity.ValidPhone(phone) && (c.s.cfg.Local || c.s.cfg.Senders["sms"] != nil) {
		var match bool
		if err := db.QueryRowContext(c.ctx(), "SELECT EXISTS(SELECT 1 FROM users WHERE id=? AND phone_key=?)", uid, c.s.auth.PhoneKey(phone)).Scan(&match); err != nil {
			return "", err
		}
		if match {
			return phone, nil
		}
	}
	return "", fail(400, "contact_unavailable", "请使用当前账号已验证且可用的手机号或安全邮箱")
}
func (c *request) boundContact(db reader, v verificationIntent) (string, error) {
	var seed, method string
	err := db.QueryRowContext(c.ctx(), "SELECT seed,factor_type FROM kit_fed_mfa WHERE user_id=? AND confirmed=1", v.User).Scan(&seed, &method)
	if err != nil || method != v.Method || identity.Digest(seed) != v.Factor {
		return "", unauthorized
	}
	address, err := c.s.federation().keys.Open("contact:"+v.User+":"+method, seed)
	if err != nil {
		return "", unauthorized
	}
	actual, err := c.checkContact(db, v.User, method, address)
	if err != nil || actual != address {
		return "", fail(403, "contact_unavailable", "原验证渠道不可用，请使用一次性恢复码")
	}
	return address, nil
}

func (c *request) verificationLimit(uid, purpose string) error {
	if err := c.limit("verification:ip:"+c.ip, 60, 3600); err != nil {
		return err
	}
	if err := c.limit("verification:user:"+uid, 10, 3600); err != nil {
		return err
	}
	return c.limit("verification:minute:"+uid+":"+purpose, 1, 60)
}

func sendLoginFactor(c *request, _ p.Empty) (p.VerificationChallenge, error) {
	if err := c.checkLoginIP(); err != nil {
		return p.VerificationChallenge{}, err
	}
	v, err := c.verificationIntent()
	if err != nil || v.Purpose != "login" || v.recoveryOnly() {
		return p.VerificationChallenge{}, denied
	}
	address, err := c.boundContact(c.s.db, v)
	if err != nil {
		return p.VerificationChallenge{}, err
	}
	if err = c.verificationLimit(v.User, v.Purpose); err != nil {
		return p.VerificationChallenge{}, err
	}
	return c.deliverVerification(v, address, "")
}

func sendVerification(c *request, in p.VerificationRequest) (p.VerificationChallenge, error) {
	var v verificationIntent
	var address, recovery string
	if c.isBearer {
		return p.VerificationChallenge{}, denied
	}
	if in.Method != "sms" && in.Method != "email" || in.Purpose != "setup" && in.Purpose != "disable" && in.Purpose != "verify" {
		return p.VerificationChallenge{}, bad("challenge")
	}
	_, err := mutate(c, nil, c.login.UserID, func(tx *sql.Tx) (p.Empty, error) {
		uid := c.login.UserID
		if in.Purpose != "verify" {
			if err := c.confirmedLogin(); err != nil {
				return p.Empty{}, err
			}
		}
		var err error
		if in.Purpose == "disable" {
			var seed string
			if err = tx.QueryRowContext(c.ctx(), "SELECT seed FROM kit_fed_mfa WHERE user_id=? AND confirmed=1 AND factor_type=?", uid, in.Method).Scan(&seed); err != nil {
				return p.Empty{}, err
			}
			v = c.newVerification(uid, c.login.ID, in.Method, in.Purpose, seed)
			address, err = c.boundContact(tx, v)
		} else {
			address, err = c.checkContact(tx, uid, in.Method, in.Phone)
		}
		if err != nil {
			return p.Empty{}, err
		}
		if in.Purpose == "verify" {
			v = c.newVerification(uid, c.login.ID, in.Method, in.Purpose, address)
			if in.Method == "sms" {
				v.Factor = c.s.auth.PhoneKey(address)
			}
		}
		if in.Purpose == "setup" {
			var ready bool
			if err = tx.QueryRowContext(c.ctx(), "SELECT EXISTS(SELECT 1 FROM kit_profiles WHERE user_id=? AND account<>'' AND LENGTH(password)>0)", uid).Scan(&ready); err != nil {
				return p.Empty{}, err
			}
			if !ready {
				return p.Empty{}, fail(409, "password_required", "请先在个人中心设置密码，保留独立的主认证方式")
			}
			seed, err := c.s.federation().keys.Seal("contact:"+uid+":"+in.Method, address)
			if err != nil {
				return p.Empty{}, err
			}
			v = c.newVerification(uid, c.login.ID, in.Method, in.Purpose, seed)
			recovery = random(32)
			if _, err = tx.ExecContext(c.ctx(), "DELETE FROM kit_fed_mfa WHERE user_id=? AND confirmed=0", uid); err != nil {
				return p.Empty{}, err
			}
			if err = revisionUpdated(tx.ExecContext(c.ctx(), `INSERT INTO kit_fed_mfa(user_id,seed,confirmed,owner_session,expires_at,last_step,recovery_hash,factor_type) VALUES(?,?,0,?,?,-1,?,?)`, uid, seed, c.login.ID, v.Expires, identity.Digest(recovery), in.Method)); err != nil {
				return p.Empty{}, err
			}
		}
		return p.Empty{}, c.verificationLimit(uid, in.Purpose)
	})
	if err != nil {
		return p.VerificationChallenge{}, err
	}
	return c.deliverVerification(v, address, recovery)
}

func (c *request) deliverVerification(v verificationIntent, address, recovery string) (p.VerificationChallenge, error) {
	var out p.VerificationChallenge
	number, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return out, err
	}
	code := fmt.Sprintf("%06d", number)
	// 网络调用在业务事务结束后执行，渠道未接受前不激活验证码。
	if c.s.cfg.Local {
		out.LocalCode = code
	} else {
		title := map[string]string{"login": "登录二次验证", "setup": "启用二次验证", "disable": "停用二次验证", "verify": "敏感操作身份复核"}[v.Purpose]
		body := code
		if v.Method == "email" {
			body = title + "验证码为 " + code + "，请在三分钟内使用，勿转发。"
		}
		sender := c.s.cfg.Senders[v.Method]
		// 重发会替换验证码，必须使用新的投递编号，避免中继误作同一次请求。
		if sender == nil || sender.Send(c.ctx(), notify.Message{ID: identity.ID(), To: address, Subject: title, Body: body}) != nil {
			return p.VerificationChallenge{}, fail(503, "delivery_failed", "验证码发送失败")
		}
	}
	err = storage.Write(c.ctx(), c.s.db, func(tx *sql.Tx) error {
		if err := c.s.lockSystem(c.ctx(), tx); err != nil {
			return err
		}
		if v.Expires <= c.now() {
			return unauthorized
		}
		if _, err := tx.ExecContext(c.ctx(), "DELETE FROM kit_fed_pending WHERE proof=? AND purpose='verification'", identity.Digest(v.ID)); err != nil {
			return err
		}
		return c.ticket(tx, "verification", v.ID, identity.MAC(c.s.auth.Secret, "verify:"+v.ID+":"+code), v.Expires-c.now())
	})
	if err != nil {
		return p.VerificationChallenge{}, err
	}
	out.Method, out.ExpiresAt, out.Recovery = v.Method, v.Expires, recovery
	return out, c.verificationCookie(v)
}

func (c *request) redeemVerification(tx *sql.Tx, v verificationIntent, code string) error {
	if len(code) != 6 || v.recoveryOnly() {
		return factorRequired
	}
	if err := c.limit("verification:attempt:"+v.ID, 5, verificationTTL); err != nil {
		return err
	}
	var hash string
	if err := c.consume(tx, "verification", v.ID, &hash); err != nil {
		return factorRequired
	}
	if !hmac.Equal([]byte(hash), []byte(identity.MAC(c.s.auth.Secret, "verify:"+v.ID+":"+code))) {
		return factorRequired
	}
	return nil
}

func (c *request) verifyContactFactor(tx *sql.Tx, uid, method, seed, code string, setup bool) error {
	purpose, session, primary := "login", "", c.primaryMethod()
	if setup {
		purpose, session, primary = "setup", c.login.ID, ""
	} else if c.op.Name == "DisableFactor" {
		purpose, session, primary = "disable", c.login.ID, ""
	}
	v, err := c.verificationIntent()
	if err != nil || v.Purpose != purpose || v.User != uid || v.Method != method || v.Session != session || v.Factor != identity.Digest(seed) || v.Primary != primary {
		if purpose == "login" {
			v = c.newVerification(uid, "", method, "login", seed)
			v.Primary = primary
			if err = c.verificationCookie(v); err != nil {
				return err
			}
		}
		return factorRequired
	}
	if err = c.redeemVerification(tx, v, code); err != nil {
		return err
	}
	if purpose == "login" {
		c.r = c.r.WithContext(context.WithValue(c.ctx(), verifiedLoginFactor{}, true))
	}
	return nil
}

func verifyRecentSession(c *request, in p.OAuthFactor) (p.Empty, error) {
	if c.isBearer {
		return p.Empty{}, denied
	}
	return mutate(c, nil, c.login.UserID, func(tx *sql.Tx) (p.Empty, error) {
		if in.Method == "totp" {
			if len(in.OTP) != 6 {
				return p.Empty{}, denied
			}
			var enabled bool
			if err := tx.QueryRowContext(c.ctx(), "SELECT EXISTS(SELECT 1 FROM kit_fed_mfa WHERE user_id=? AND factor_type='totp' AND confirmed=1)", c.login.UserID).Scan(&enabled); err != nil {
				return p.Empty{}, err
			}
			if !enabled {
				return p.Empty{}, denied
			}
			if err := c.verifyFactor(tx, c.login.UserID, in.OTP, false); err != nil {
				return p.Empty{}, err
			}
			return p.Empty{}, identity.Updated(tx.ExecContext(c.ctx(), "UPDATE kit_fed_devices SET verified_until=? WHERE session_id=?", c.now()+300, c.login.ID))
		}
		v, err := c.verificationIntent()
		if err != nil || (in.Method != "" && in.Method != v.Method) || v.Purpose != "verify" || v.User != c.login.UserID || v.Session != c.login.ID {
			return p.Empty{}, denied
		}
		if v.Method == "email" {
			address, err := c.checkContact(tx, v.User, "email", "")
			if err != nil || identity.Digest(address) != v.Factor {
				return p.Empty{}, denied
			}
		}
		if v.Method == "sms" {
			var match bool
			if err = tx.QueryRowContext(c.ctx(), "SELECT EXISTS(SELECT 1 FROM users WHERE id=? AND phone_key=?)", v.User, v.Factor).Scan(&match); err != nil {
				return p.Empty{}, err
			}
			if !match {
				return p.Empty{}, denied
			}
		}
		if err = c.redeemVerification(tx, v, in.OTP); err != nil {
			return p.Empty{}, err
		}
		return p.Empty{}, identity.Updated(tx.ExecContext(c.ctx(), "UPDATE kit_fed_devices SET verified_until=? WHERE session_id=?", c.now()+300, c.login.ID))
	})
}
