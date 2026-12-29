package identity

import (
	"context"
	"database/sql"
)

// LoginChecks 在同一事务中完成额外验证和设备登记，避免二次认证前产生可用会话。
type LoginChecks struct {
	RegisterOnly, ExistingOnly bool
	Before                     func(*sql.Tx, string) error
	After                      func(*sql.Tx, Session) error
}

func (s *Store) Login(ctx context.Context, req Request, id, phone, code string, verify Verify) (Session, error) {
	return s.LoginChecked(ctx, req, id, phone, code, verify, LoginChecks{})
}

func (s *Store) IssueChecked(ctx context.Context, tx *sql.Tx, req Request, uid, method string, checks LoginChecks) (Session, error) {
	if checks.Before != nil {
		if err := checks.Before(tx, uid); err != nil {
			return Session{}, err
		}
	}
	v, err := s.Issue(ctx, tx, req, uid, method)
	if err == nil && checks.After != nil {
		err = checks.After(tx, v)
	}
	if err != nil {
		return Session{}, err
	}
	return v, nil
}

// LookupSession 在调用方已核验凭据后重新读取会话、账号及权限归属，不能单独用作登录依据。
func (s *Store) LookupSession(ctx context.Context, db Reader, uid, sid string) (Session, error) {
	var v Session
	var phone string
	var disabled bool
	err := db.QueryRowContext(ctx, `SELECT s.id,s.user_id,s.csrf,s.created_at,s.expires_at,s.last_seen,u.role,u.phone_key,u.disabled,coalesce(m.method,'sms')
    FROM sessions s JOIN users u ON u.id=s.user_id LEFT JOIN kit_methods m ON m.session_id=s.id
    WHERE s.id=? AND s.user_id=? AND s.expires_at>?`, sid, uid, s.now()).Scan(&v.ID, &v.UserID, &v.CSRF, &v.Created, &v.Expires, &v.LastSeen, &v.Role, &phone, &disabled, &v.Method)
	return s.current(v, phone, disabled, err)
}
