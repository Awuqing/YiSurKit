package platform

import (
	"database/sql"
	"errors"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const accessLifetime = 15 * 60

func authenticateBearer(c *request, db reader, token string) (identity.Session, error) {
	claims, err := c.s.federation().keys.Verify(token, c.now())
	if err != nil {
		return identity.Session{}, unauthorized
	}
	var ok bool
	err = db.QueryRowContext(c.ctx(), "SELECT EXISTS(SELECT 1 FROM kit_fed_grants WHERE session_id=? AND access_id=? AND expires_at>?)", claims.Session, claims.ID, c.now()).Scan(&ok)
	if err != nil {
		return identity.Session{}, err
	}
	if !ok {
		return identity.Session{}, unauthorized
	}
	v, err := c.s.auth.LookupSession(c.ctx(), db, claims.Subject, claims.Session)
	// Bearer 不向调用方暴露浏览器会话的 CSRF 凭据。
	v.CSRF = ""
	return v, err
}

func (c *request) tokenPair(v identity.Session, jti string) (p.AccessPair, error) {
	out := p.AccessPair{ExpiresAt: min(c.now()+accessLifetime, v.Expires), RefreshExpiresAt: v.Expires, RefreshToken: random(32)}
	token, err := c.s.federation().keys.Sign(v.UserID, v.ID, jti, c.now(), out.ExpiresAt)
	out.AccessToken = token
	return out, err
}

func issueTokens(c *request, _ p.Empty) (p.AccessPair, error) {
	if c.isBearer {
		return p.AccessPair{}, denied
	}
	if err := c.limit("api-token:"+c.login.ID, 10, 300); err != nil {
		return p.AccessPair{}, err
	}
	return mutate(c, nil, c.login.ID, func(tx *sql.Tx) (p.AccessPair, error) {
		jti := identity.ID()
		pair, err := c.tokenPair(c.login, jti)
		if err != nil {
			return p.AccessPair{}, err
		}
		if _, err = tx.ExecContext(c.ctx(), "DELETE FROM kit_fed_grants WHERE session_id=?", c.login.ID); err != nil {
			return p.AccessPair{}, err
		}
		_, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_fed_grants(grant_id,session_id,access_id,refresh_hash,expires_at) VALUES(?,?,?,?,?)",
			identity.ID(), c.login.ID, jti, identity.Digest(pair.RefreshToken), pair.RefreshExpiresAt)
		return pair, err
	})
}

func (c *request) revokeSessionAccess(tx *sql.Tx, sid string) error {
	if _, err := tx.ExecContext(c.ctx(), "DELETE FROM kit_fed_grants WHERE session_id=?", sid); err != nil {
		return err
	}
	_, err := tx.ExecContext(c.ctx(), "DELETE FROM kit_fed_external WHERE session_id=?", sid)
	return err
}
func revokeTokens(c *request, _ p.Empty) (p.Empty, error) {
	return mutate(c, nil, c.login.ID, func(tx *sql.Tx) (p.Empty, error) {
		return p.Empty{}, c.revokeSessionAccess(tx, c.login.ID)
	})
}

// 浏览器和 API 共用绝对会话上限，任何分支都不能通过续期恢复已经过期的会话。
func (c *request) extendSession(tx *sql.Tx, v identity.Session) (int64, error) {
	now := c.now()
	expires := min(v.Created+identity.AbsoluteLifetime, now+identity.Lifetime)
	if expires <= now {
		return 0, unauthorized
	}
	return expires, identity.Updated(tx.ExecContext(c.ctx(), "UPDATE sessions SET last_seen=?,expires_at=? WHERE id=? AND expires_at>?", now, expires, v.ID, now))
}

func renewBrowser(c *request, _ p.Empty) (p.Empty, error) {
	if c.isBearer {
		return p.Empty{}, denied
	}
	var expires int64
	err := storage.Write(c.ctx(), c.s.db, func(tx *sql.Tx) error {
		if err := c.authenticate(tx); err != nil {
			return err
		}
		var err error
		expires, err = c.extendSession(tx, c.login)
		return err
	})
	if err == nil {
		c.cookie(c.token, int(expires-c.now()))
	}
	return p.Empty{}, err
}

func refreshTokens(c *request, in p.AccessRefresh) (p.AccessPair, error) {
	if len(in.RefreshToken) != 43 {
		return p.AccessPair{}, unauthorized
	}
	if err := c.limit("api-refresh:"+c.ip, 60, 300); err != nil {
		return p.AccessPair{}, err
	}
	old := identity.Digest(in.RefreshToken)
	var out p.AccessPair
	var replay bool
	err := storage.Write(c.ctx(), c.s.db, func(tx *sql.Tx) error {
		if err := c.s.lockSystem(c.ctx(), tx); err != nil {
			return err
		}
		var grant, sid, uid string
		err := tx.QueryRowContext(c.ctx(), `SELECT g.grant_id,g.session_id,s.user_id FROM kit_fed_grants g JOIN sessions s ON s.id=g.session_id
            WHERE g.refresh_hash=? AND g.expires_at>?`, old, c.now()).Scan(&grant, &sid, &uid)
		if errors.Is(err, sql.ErrNoRows) {
			// 旧刷新凭据被再次使用时撤销整个授权链。先提交撤销，再返回拒绝。
			err = tx.QueryRowContext(c.ctx(), `SELECT g.grant_id,g.session_id,s.user_id FROM kit_fed_spent r JOIN kit_fed_grants g ON g.grant_id=r.grant_id
                JOIN sessions s ON s.id=g.session_id WHERE r.refresh_hash=?`, old).Scan(&grant, &sid, &uid)
			if errors.Is(err, sql.ErrNoRows) {
				return unauthorized
			}
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(c.ctx(), "DELETE FROM kit_fed_grants WHERE grant_id=?", grant); err != nil {
				return err
			}
			replay = true
			return identity.Audit(c.ctx(), tx, uid, "token.replay_revoke", sid, c.id, c.now())
		}
		if err != nil {
			return err
		}
		v, err := c.s.auth.LookupSession(c.ctx(), tx, uid, sid)
		if err != nil {
			return err
		}
		if err = checkLoginSession(c, tx, v); err != nil {
			return err
		}
		if v.Expires, err = c.extendSession(tx, v); err != nil {
			return err
		}
		jti := identity.ID()
		out, err = c.tokenPair(v, jti)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_fed_spent(refresh_hash,grant_id) VALUES(?,?)", old, grant); err != nil {
			return err
		}
		if err = identity.Updated(tx.ExecContext(c.ctx(), "UPDATE kit_fed_grants SET access_id=?,refresh_hash=?,expires_at=? WHERE grant_id=? AND refresh_hash=?",
			jti, identity.Digest(out.RefreshToken), out.RefreshExpiresAt, grant, old)); err != nil {
			return err
		}
		return c.audit(tx, uid, sid)
	})
	if replay && err == nil {
		err = unauthorized
	}
	if err != nil {
		return p.AccessPair{}, err
	}
	return out, nil
}
