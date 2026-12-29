package identity

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const (
	Lifetime         = 8 * 3600
	AbsoluteLifetime = 7 * 86400
)

// Audit 与被记录的写操作在同一事务提交。禁止写入验证码、明文凭据与请求体。
func Audit(ctx context.Context, tx *sql.Tx, actor, action, target, request string, now int64) error {
	return AuditWithID(ctx, tx, ID(), actor, action, target, request, now)
}

// AuditWithID 让宿主可以在同一事务中关联系统生成的审计编号。
func AuditWithID(ctx context.Context, tx *sql.Tx, id, actor, action, target, request string, now int64) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO audit_logs(id,actor_id,action,resource_id,result,request_id,created_at) VALUES(?,?,?,?,?,?,?)", id, actor, action, target, "success", request, now)
	return err
}
func (s *Store) Failed(ctx context.Context, r Request, method string) {
	// 记录失败时不保留未验证的账号信息。
	_, _ = s.DB.ExecContext(ctx, "INSERT INTO kit_login_log(id,user_id,method,client,result,request_id,created) VALUES(?,?,?,?,?,?,?)", ID(), "", method, r.Client, "failed", r.ID, s.now())
}
func (s *Store) Issue(ctx context.Context, tx *sql.Tx, req Request, uid, method string) (Session, error) {
	var v Session
	var key string
	var disabled bool
	if err := tx.QueryRowContext(ctx, "SELECT role,phone_key,disabled FROM users WHERE id=?"+s.lockRow(), uid).Scan(&v.Role, &key, &disabled); err != nil {
		return v, err
	}
	if key == s.OwnerKey() {
		v.Owner = true
		v.Role = "admin"
	} else if disabled {
		return Session{}, ErrForbidden
	}
	v.ID = ID()
	v.UserID = uid
	v.Token = Random(32)
	v.CSRF = Random(32)
	v.Method = method
	v.Created = s.now()
	v.Expires = v.Created + Lifetime
	if _, err := tx.ExecContext(ctx, "INSERT INTO sessions(id,user_id,token_hash,csrf,client,created_at,last_seen,expires_at) VALUES(?,?,?,?,?,?,?,?)", v.ID, uid, Digest(v.Token), v.CSRF, req.Client, v.Created, v.Created, v.Expires); err != nil {
		return Session{}, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO kit_methods VALUES(?,?)", v.ID, method); err != nil {
		return Session{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id=? AND rowid NOT IN (
        SELECT seq FROM (SELECT rowid AS seq FROM sessions WHERE user_id=? ORDER BY created_at DESC,rowid DESC LIMIT 10) AS recent
    )`, uid, uid); err != nil {
		return Session{}, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO kit_login_log(id,user_id,method,client,result,request_id,created) VALUES(?,?,?,?,?,?,?)", ID(), uid, method, req.Client, "success", req.ID, v.Created); err != nil {
		return Session{}, err
	}
	return v, Audit(ctx, tx, uid, "sso.login", v.ID, req.ID, v.Created)
}

// Lookup 也可在业务事务内调用，从当前数据库快照重新确认撤权情况。
func (s *Store) Lookup(ctx context.Context, db Reader, token string) (Session, error) {
	if len(token) != 43 {
		return Session{}, ErrExpired
	}
	var v Session
	var phone string
	var disabled bool
	err := db.QueryRowContext(ctx, `SELECT s.id,s.user_id,s.csrf,s.created_at,s.expires_at,s.last_seen,u.role,u.phone_key,u.disabled,coalesce(m.method,'sms')
 FROM sessions s JOIN users u ON s.user_id=u.id LEFT JOIN kit_methods m ON m.session_id=s.id
 WHERE s.token_hash=? AND s.expires_at>?`, Digest(token), s.now()).Scan(&v.ID, &v.UserID, &v.CSRF, &v.Created, &v.Expires, &v.LastSeen, &v.Role, &phone, &disabled, &v.Method)
	return s.current(v, phone, disabled, err)
}

// LookupReference 仅供已认证的内部服务校验主体引用，不能代替用户登录认证。
// 同时校验会话和用户的归属，不读取令牌、CSRF 或联系方式，也不刷新会话。
func (s *Store) LookupReference(ctx context.Context, db Reader, userID, sessionID string) (Session, error) {
	if userID == "" || sessionID == "" {
		return Session{}, ErrExpired
	}
	var v Session
	var phoneKey string
	var disabled bool
	err := db.QueryRowContext(ctx, `SELECT s.id,s.user_id,s.expires_at,u.role,u.phone_key,u.disabled
 FROM sessions s JOIN users u ON s.user_id=u.id
 WHERE s.user_id=? AND s.id=? AND s.expires_at>?`, userID, sessionID, s.now()).Scan(&v.ID, &v.UserID, &v.Expires, &v.Role, &phoneKey, &disabled)
	return s.current(v, phoneKey, disabled, err)
}

func (s *Store) current(v Session, phone string, disabled bool, err error) (Session, error) {
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrExpired
	}
	if err != nil {
		return Session{}, err
	}
	if phone == s.OwnerKey() {
		v.Owner = true
		v.Role = "admin"
	} else if disabled {
		return Session{}, ErrExpired
	}
	return v, nil
}
func (s *Store) Authenticate(ctx context.Context, token string) (Session, error) {
	v, e := s.Lookup(ctx, s.DB, token)
	if e != nil {
		return v, e
	}
	if s.now()-v.LastSeen > 60 {
		_, e = s.DB.ExecContext(ctx, "UPDATE sessions SET last_seen=? WHERE id=?", s.now(), v.ID)
	}
	return v, e
}
func (s *Store) Refresh(ctx context.Context, v Session) (Session, error) {
	now := s.now()
	v.Expires = min(now+Lifetime, v.Created+AbsoluteLifetime)
	if v.Expires <= now {
		return Session{}, ErrExpired
	}
	old := v.CSRF
	v.Token = Random(32)
	v.CSRF = Random(32)
	err := Updated(s.DB.ExecContext(ctx, "UPDATE sessions SET token_hash=?,csrf=?,expires_at=?,last_seen=? WHERE id=? AND csrf=? AND expires_at>?", Digest(v.Token), v.CSRF, v.Expires, now, v.ID, old, now))
	return v, err
}

type Active struct {
	ID, Client        string
	LastSeen, Expires int64
}

func (s *Store) Active(ctx context.Context, uid string) ([]Active, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT id,client,last_seen,expires_at FROM sessions WHERE user_id=? AND expires_at>? ORDER BY last_seen DESC,rowid DESC", uid, s.now())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Active{}
	for rows.Next() {
		var v Active
		if e := rows.Scan(&v.ID, &v.Client, &v.LastSeen, &v.Expires); e != nil {
			return nil, e
		}
		items = append(items, v)
	}
	return items, rows.Err()
}
func (s *Store) Revoke(ctx context.Context, uid, id, req string) error {
	return storage.Write(ctx, s.DB, func(tx *sql.Tx) error {
		e := Updated(tx.ExecContext(ctx, "DELETE FROM sessions WHERE id=? AND user_id=?", id, uid))
		if errors.Is(e, ErrRevision) {
			return sql.ErrNoRows
		}
		if e != nil {
			return e
		}
		return Audit(ctx, tx, uid, "sso.revoke", id, req, s.now())
	})
}
