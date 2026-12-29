package platform

import (
	"database/sql"
	"errors"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const sessionAge = identity.Lifetime

var accountName = regexp.MustCompile(`^[a-z][a-z0-9_.-]{2,63}$`)

func (c *request) startSession(tx *sql.Tx, id, method, otp string) error {
	v, err := c.s.auth.IssueChecked(c.ctx(), tx, c.metadata(), id, method, c.loginChecks(otp))
	if err != nil {
		return err
	}
	c.token = v.Token
	return c.authenticate(tx)
}
func (c *request) recentCode() bool {
	until, _ := c.ctx().Value(recentVerification{}).(int64)
	return !c.isBearer && (until > c.now() || (c.login.Method == "sms" || c.login.Method == "email") && c.login.Created >= c.now()-300)
}
func handleSetAccount(c *request, in p.AccountCredentials) (p.User, error) {
	if !c.actor.Editable("account") {
		return p.User{}, denied
	}
	account := strings.ToLower(strings.TrimSpace(in.Account))
	if !accountName.MatchString(account) || len(in.Password) > 72 || utf8.RuneCountInString(in.Password) < 12 || strings.TrimSpace(in.Password) == "" {
		return p.User{}, bad("account/password")
	}
	verify := fail(403, "sms_required", "请先通过短信或已验证邮箱重新登录")
	if c.isBearer || !c.recentCode() {
		return p.User{}, verify
	}
	id := c.session.User.ID
	if err := c.limit("set-account:"+id, 5, 300); err != nil {
		return p.User{}, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
	if err != nil {
		return p.User{}, err
	}
	return mutate(c, nil, id, func(tx *sql.Tx) (p.User, error) {
		if !c.actor.Editable("account") {
			return p.User{}, denied
		}
		if !c.recentCode() {
			return p.User{}, verify
		}
		if err := c.s.auth.EnsureProfile(c.ctx(), tx, id); err != nil {
			return p.User{}, err
		}
		if err := c.passwordChange(tx, id, in.Password, hash); err != nil {
			return p.User{}, err
		}
		r, err := tx.ExecContext(c.ctx(), "UPDATE kit_profiles SET account=?,password=? WHERE user_id=?", account, hash, id)
		if storage.IsUniqueViolation(err) {
			return p.User{}, fail(409, "account_exists", "账号名不可用")
		}
		if err != nil {
			return p.User{}, err
		}
		if n, _ := r.RowsAffected(); n == 0 {
			return p.User{}, fail(409, "account_exists", "账号名不可用")
		}
		if _, err = tx.ExecContext(c.ctx(), "UPDATE users SET revision=revision+1 WHERE id=?", id); err != nil {
			return p.User{}, err
		}
		if c.s.federation() != nil {
			err = c.revokeOtherSessions(tx, id, c.login.ID)
		} else {
			_, err = tx.ExecContext(c.ctx(), "DELETE FROM sessions WHERE user_id=? AND id<>?", id, c.login.ID)
		}
		if err != nil {
			return p.User{}, err
		}
		return c.user(tx, id)
	})
}

var dummyHash = sync.OnceValue(func() []byte {
	hash, err := bcrypt.GenerateFromPassword([]byte(random(24)), bcrypt.DefaultCost)
	if err != nil {
		panic("密码服务初始化失败")
	}
	return hash
})

func handleAccountLogin(c *request, in p.AccountCredentials) (p.Session, error) {
	if err := c.checkLoginIP(); err != nil {
		return p.Session{}, err
	}
	account := strings.ToLower(strings.TrimSpace(in.Account))
	where, identifier := "account=?", account
	switch {
	case accountName.MatchString(account):
	case c.s.federation() != nil && identity.ValidPhone(account):
		where, identifier = "phone_key=?", c.s.auth.PhoneKey(account)
	case c.s.federation() != nil && normalizedEmail(account) != "":
		where = "user_id IN (SELECT user_id FROM kit_fed_emails WHERE address=?)"
	default:
		return p.Session{}, unauthorized
	}
	if len(in.Password) > 72 || in.Password == "" {
		return p.Session{}, unauthorized
	}
	if err := c.limit("login:account:"+c.ip, 30, 300); err != nil {
		return p.Session{}, err
	}
	if err := c.limit("account:"+identity.MAC(c.s.auth.Secret, account), 8, 300); err != nil {
		return p.Session{}, err
	}
	var id string
	var hash []byte
	find := " FROM kit_profiles JOIN users ON id=user_id WHERE account<>'' AND disabled=0 AND " + where
	err := c.s.db.QueryRowContext(c.ctx(), "SELECT user_id,password"+find, identifier).Scan(&id, &hash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return p.Session{}, err
	}
	// 不存在的账号同样执行密码比较。计算期间不占用数据库事务。
	dummy := dummyHash()
	if id == "" || len(hash) == 0 {
		id = ""
		hash = dummy
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(in.Password)) != nil || id == "" {
		c.s.auth.Failed(c.ctx(), c.metadata(), "account")
		if err := c.passwordFailure(id, hash); err != nil {
			return p.Session{}, err
		}
		return p.Session{}, unauthorized
	}

	err = storage.Write(c.ctx(), c.s.db, func(tx *sql.Tx) error {
		if err := c.s.lockSystem(c.ctx(), tx); err != nil {
			return err
		}
		var ok bool
		err := tx.QueryRowContext(c.ctx(), "SELECT EXISTS(SELECT 1"+find+" AND id=? AND password=?)", identifier, id, hash).Scan(&ok)
		if err != nil {
			return err
		}
		if !ok {
			return unauthorized
		}
		if err := c.passwordFresh(tx, id); err != nil {
			return err
		}
		if err := c.startSession(tx, id, "account", in.OTP); err != nil {
			return err
		}
		if c.s.federation() != nil {
			_, err = tx.ExecContext(c.ctx(), "DELETE FROM kit_fed_password_guard WHERE user_id=? AND required_at=0", id)
		}
		return err
	})
	if err != nil {
		if errors.Is(err, unauthorized) {
			c.s.auth.Failed(c.ctx(), c.metadata(), "account")
		}
		return p.Session{}, err
	}
	c.cookie(c.token, sessionAge)
	return c.session, nil
}
