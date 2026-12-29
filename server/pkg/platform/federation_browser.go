package platform

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const trustedLifetime = 30 * 24 * 3600

type browserCookieKey struct{}

func (c *request) browserHash(uid string, create bool) string {
	cookies := c.r.CookiesNamed(c.s.cookieName + "_browser")
	var token string
	if len(cookies) == 1 && len(cookies[0].Value) == 43 {
		token = cookies[0].Value
	} else if !create {
		return ""
	} else {
		token = random(32)
	}
	if create {
		// 用于识别常用设备，不是登录凭据，也不能省略 MFA。
		cookie := &http.Cookie{Name: c.s.cookieName + "_browser", Value: token, Path: c.s.cfg.BasePath + "/v1", Secure: !c.s.cfg.Local, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: 90 * 86400}
		c.r = c.r.WithContext(context.WithValue(c.ctx(), browserCookieKey{}, cookie))
	}
	return identity.MAC(c.s.auth.Secret, "browser:"+uid+":"+token)
}

func (c *request) rememberBrowser(tx *sql.Tx, v identity.Session) error {
	hash := c.browserHash(v.UserID, true)
	var id, ip string
	var trusted, lastAlert int64
	err := tx.QueryRowContext(c.ctx(), "SELECT id,ip,trusted_until,alert_at FROM kit_fed_browsers WHERE user_id=? AND browser_hash=?"+lockRow(c.s.db), v.UserID, hash).Scan(&id, &ip, &trusted, &lastAlert)
	now, client := c.now(), c.metadata().Client
	var alert bool
	if errors.Is(err, sql.ErrNoRows) {
		if err = tx.QueryRowContext(c.ctx(), "SELECT EXISTS(SELECT 1 FROM kit_fed_browsers WHERE user_id=?)", v.UserID).Scan(&alert); err != nil {
			return err
		}
		id = identity.ID()
		_, err = tx.ExecContext(c.ctx(), `INSERT INTO kit_fed_browsers(id,user_id,browser_hash,client,ip,last_login,trusted_until,alert_at) VALUES(?,?,?,?,?,?,0,0)`,
			id, v.UserID, hash, client, c.ip, now)
	} else if err == nil {
		alert = ip != c.ip && trusted <= now && lastAlert < now-300
		_, err = tx.ExecContext(c.ctx(), "UPDATE kit_fed_browsers SET ip=?,client=?,last_login=? WHERE id=?", c.ip, client, now, id)
	}
	if err != nil {
		return err
	}
	if alert {
		if _, err = tx.ExecContext(c.ctx(), "UPDATE kit_fed_browsers SET alert_at=? WHERE id=?", now, id); err != nil {
			return err
		}
		body := fmt.Sprintf("%s，%s 从 %s 登录。如果不是本人操作，请在个人中心退出其他设备并修改密码。", time.Unix(now, 0).UTC().Format(time.RFC3339), client, c.ip)
		if err = c.s.inbox(c.ctx(), tx, v.UserID, "security", "新设备或登录地址变更", body, ""); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_fed_origin(session_id,browser_id) VALUES(?,?)", v.ID, id); err != nil {
		return err
	}
	_, err = tx.ExecContext(c.ctx(), "DELETE FROM kit_fed_browsers WHERE user_id=? AND last_login<?", v.UserID, now-90*86400)
	return err
}

func loginBrowsers(c *request, _ p.Empty) (p.LoginBrowsers, error) {
	items, err := storage.List(c.ctx(), c.s.db, `SELECT b.id,b.client,b.ip,b.last_login,b.trusted_until,b.alert_at,
        EXISTS(SELECT 1 FROM kit_fed_origin o WHERE o.session_id=? AND o.browser_id=b.id)
        FROM kit_fed_browsers b WHERE b.user_id=? ORDER BY b.last_login DESC,b.id LIMIT 50`,
		[]any{c.login.ID, c.login.UserID}, func(row scanner) (p.LoginBrowser, error) {
			var b p.LoginBrowser
			err := row.Scan(&b.ID, &b.Client, &b.IP, &b.LastLogin, &b.TrustedUntil, &b.AlertAt, &b.Current)
			return b, err
		})
	return p.LoginBrowsers{Items: items}, err
}

func trustBrowser(c *request, in p.BrowserTrust) (p.Empty, error) {
	if err := c.confirmedLogin(); err != nil {
		return p.Empty{}, err
	}
	id := c.path("id")
	return mutate(c, nil, id, func(tx *sql.Tx) (p.Empty, error) {
		q := "UPDATE kit_fed_browsers SET trusted_until=? WHERE user_id=? AND id=?"
		args := []any{int64(0), c.login.UserID, id}
		if in.Trusted {
			q += " AND browser_hash=? AND id IN (SELECT browser_id FROM kit_fed_origin WHERE session_id=?)"
			args[0] = c.now() + trustedLifetime
			args = append(args, c.browserHash(c.login.UserID, false), c.login.ID)
		}
		if err := identity.Updated(tx.ExecContext(c.ctx(), q, args...)); err != nil {
			return p.Empty{}, err
		}
		if !in.Trusted {
			_, err := tx.ExecContext(c.ctx(), "DELETE FROM sessions WHERE user_id=? AND id<>? AND id IN (SELECT session_id FROM kit_fed_origin WHERE browser_id=?)", c.login.UserID, c.login.ID, id)
			return p.Empty{}, err
		}
		return p.Empty{}, nil
	})
}
