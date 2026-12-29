// Package identity 保存宿主账号、单点登录会话和审计。短信提供者和注册策略由宿主注入。
package identity

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

type Reader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}
type Store struct {
	DB           *sql.DB
	Secret       []byte
	AdminPhone   string
	Local        bool
	Clock        func() time.Time
	Registration func(context.Context, *sql.Tx) (bool, error)
	// AccessChanged 在主角色改变或停用账号的事务内调用。宿主可同步收回业务分工，返回错误将回滚整次变更。
	AccessChanged func(ctx context.Context, tx *sql.Tx, actor, userID string) error
}
type Request struct{ ID, IP, Client string }
type Session struct {
	ID, UserID, Role, CSRF, Token, Method string
	Created, Expires, LastSeen            int64
	Owner                                 bool
}
type Challenge struct {
	ID, LocalCode string
	Expires       int64
}
type Deliver func(ctx context.Context, id, phone, code string, expires int64) (verification string, err error)
type Verify func(ctx context.Context, verification, phone, code string) (bool, error)

var (
	ErrExpired   = errors.New("请重新登录")
	ErrCode      = errors.New("验证码无效或已过期")
	ErrForbidden = errors.New("禁止此操作")
	ErrClosed    = errors.New("当前未开放新用户注册")
	ErrPhone     = errors.New("手机号格式错误")
	ErrLimited   = errors.New("发送过于频繁，请稍后再试")
	ErrRevision  = errors.New("数据已更新，请刷新后重试")
	ErrProvider  = errors.New("短信渠道未配置")
	ErrKey       = errors.New("幂等键无效")
	ErrConflict  = errors.New("同一操作编号不能用于不同请求")
	phonePattern = regexp.MustCompile(`^\+?[1-9][0-9]{6,14}$`)
)

func ValidPhone(s string) bool { return phonePattern.MatchString(s) }
func Random(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
func ID() string { return Random(16) }
func Digest(value string) string {
	d := sha256.Sum256([]byte(value))
	return base64.RawURLEncoding.EncodeToString(d[:])
}
func MAC(secret []byte, value string) string {
	h := hmac.New(sha256.New, secret)
	h.Write([]byte(value))
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}
func (s *Store) key(v string) string { return MAC(s.Secret, v) }
func (s *Store) now() int64 {
	if s.Clock != nil {
		return s.Clock().Unix()
	}
	return time.Now().Unix()
}
func (s *Store) PhoneKey(phone string) string { return s.key("phone:" + phone) }
func (s *Store) OwnerKey() string             { return s.PhoneKey(s.AdminPhone) }
func Mask(phone string) string {
	if len(phone) < 7 {
		return "****"
	}
	return phone[:3] + "****" + phone[len(phone)-4:]
}
func ClientName(agent string) string {
	for _, name := range []string{"Edg/", "Firefox/", "Chrome/", "Safari/"} {
		if strings.Contains(agent, name) {
			return strings.TrimSuffix(name, "/")
		}
	}
	return "其他客户端"
}
func Updated(r sql.Result, e error) error {
	if e != nil {
		return e
	}
	n, err := r.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrRevision
	}
	return nil
}

func (s *Store) lockRow() string {
	switch storage.DialectFor(s.DB) {
	case storage.PostgreSQL, storage.MySQL:
		return " FOR UPDATE"
	}
	return ""
}

// EnsureProfile 只补齐资料记录，不因其他账号占用账号名而改写其资料。
func (s *Store) EnsureProfile(ctx context.Context, tx *sql.Tx, id string) error {
	suffix := " ON CONFLICT(user_id) DO NOTHING"
	if storage.DialectFor(s.DB) == storage.MySQL {
		suffix = " ON DUPLICATE KEY UPDATE user_id=user_id"
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO kit_profiles(user_id) VALUES(?)"+suffix, id)
	return err
}

func (s *Store) Challenge(ctx context.Context, phone, ip string, deliver Deliver) (Challenge, error) {
	var out Challenge
	if !ValidPhone(phone) {
		return out, ErrPhone
	}
	now := s.now()
	key, ipKey := s.PhoneKey(phone), s.key("ip:"+ip)
	num, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return out, err
	}
	code := fmt.Sprintf("%06d", num.Int64())
	id := ID()
	hash := s.key("code:" + id + ":" + code)
	initial := ""
	if s.Local {
		initial = hash
	} else if deliver == nil {
		return out, ErrProvider
	}
	err = storage.Write(ctx, s.DB, func(tx *sql.Tx) error {
		// 同一手机号或同一 IP 的首次请求可能均没有历史记录，单锁 challenges 行不足以保护额度。
		if s.lockRow() != "" {
			var mode string
			if err := tx.QueryRowContext(ctx, "SELECT mode FROM kit_environment FOR UPDATE").Scan(&mode); err != nil {
				return err
			}
		}
		var limited bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM challenges WHERE phone_key=? AND created_at>?) OR
   (SELECT count(*) FROM challenges WHERE phone_key=? AND created_at>?)>=10 OR
   (SELECT count(*) FROM challenges WHERE ip_key=? AND created_at>?)>=60`, key, now-60, key, now-3600, ipKey, now-3600).Scan(&limited); err != nil {
			return err
		}
		if limited {
			return ErrLimited
		}
		if _, e := tx.ExecContext(ctx, "UPDATE challenges SET consumed=1 WHERE phone_key=? AND consumed=0", key); e != nil {
			return e
		}
		_, e := tx.ExecContext(ctx, `INSERT INTO challenges(id,phone_key,masked_phone,ip_key,code_hash,created_at,expires_at) VALUES(?,?,?,?,?,?,?)`, id, key, Mask(phone), ipKey, initial, now, now+300)
		return e
	})
	if err != nil {
		return out, err
	}
	out.ID = id
	out.Expires = now + 300
	if s.Local {
		out.LocalCode = code
		return out, nil
	}
	check, e := deliver(ctx, id, phone, code, out.Expires)
	if e != nil {
		return Challenge{}, e
	}
	if check != "" {
		hash = ""
	}
	e = Updated(s.DB.ExecContext(ctx, "UPDATE challenges SET code_hash=?,verification_id=? WHERE id=? AND consumed=0", hash, check, id))
	return out, e
}

// LoginChecked 不在持有写锁时访问供应商。核验结束后重新检查挑战有效期、接收人和尝试次数。
func (s *Store) LoginChecked(ctx context.Context, req Request, id, phone, code string, verify Verify, checks LoginChecks) (Session, error) {
	var out Session
	var external, recipient string
	err := s.DB.QueryRowContext(ctx, "SELECT verification_id,phone_key FROM challenges WHERE id=? AND expires_at>? AND consumed=0 AND attempts<5", id, s.now()).Scan(&external, &recipient)
	if errors.Is(err, sql.ErrNoRows) {
		s.Failed(ctx, req, "sms")
		return out, ErrCode
	}
	if err != nil {
		return out, err
	}
	var managed bool
	if external != "" && ValidPhone(phone) && s.PhoneKey(phone) == recipient {
		if verify == nil {
			return out, ErrProvider
		}
		if managed, err = verify(ctx, external, phone, code); err != nil {
			return out, err
		}
	}
	var denial error
	err = storage.Write(ctx, s.DB, func(tx *sql.Tx) error {
		now := s.now()
		var masked, hash string
		e := tx.QueryRowContext(ctx, `SELECT masked_phone,code_hash FROM challenges
   WHERE id=? AND expires_at>? AND consumed=0 AND attempts<5 AND verification_id=? AND phone_key=?`+s.lockRow(), id, now, external, recipient).Scan(&masked, &hash)
		if errors.Is(e, sql.ErrNoRows) {
			return ErrCode
		}
		if e != nil {
			return e
		}
		if (phone != "" && s.PhoneKey(phone) != recipient) || (external != "" && !managed) || (external == "" && !hmac.Equal([]byte(hash), []byte(s.key("code:"+id+":"+code)))) {
			denial = ErrCode
			_, e = tx.ExecContext(ctx, "UPDATE challenges SET attempts=attempts+1 WHERE id=?", id)
			return e
		}
		if _, e = tx.ExecContext(ctx, "UPDATE challenges SET consumed=1 WHERE id=?", id); e != nil {
			return e
		}
		var uid string
		e = tx.QueryRowContext(ctx, "SELECT id FROM users WHERE phone_key=?"+s.lockRow(), recipient).Scan(&uid)
		if checks.RegisterOnly && e == nil {
			denial = ErrConflict
			return nil
		}
		if checks.ExistingOnly && errors.Is(e, sql.ErrNoRows) {
			denial = ErrCode
			return nil
		}
		if errors.Is(e, sql.ErrNoRows) {
			if s.Registration != nil && recipient != s.OwnerKey() {
				allow, err := s.Registration(ctx, tx)
				if err != nil {
					return err
				}
				if !allow {
					denial = ErrClosed
					return nil
				}
			}
			uid = ID()
			_, e = tx.ExecContext(ctx, "INSERT INTO users(id,phone_key,masked_phone,display_name,created_at) VALUES(?,?,?,?,?)", uid, recipient, masked, "用户"+masked[len(masked)-4:], now)
		}
		if e != nil {
			return e
		}
		out, e = s.IssueChecked(ctx, tx, req, uid, "sms", checks)
		if errors.Is(e, ErrForbidden) {
			denial = e
			return nil
		}
		return e
	})
	if err == nil {
		err = denial
	}
	if err != nil {
		s.Failed(ctx, req, "sms")
		return Session{}, err
	}
	return out, nil
}
