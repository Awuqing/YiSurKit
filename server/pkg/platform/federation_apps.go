package platform

import (
	"database/sql"
	"net"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const appColumns = "id,name,redirect_uri,scope,enabled,revision,created_at"

func scanApp(row scanner) (p.OAuthApp, error) {
	var v p.OAuthApp
	err := row.Scan(&v.ID, &v.Name, &v.RedirectURI, &v.Scope, &v.Enabled, &v.Revision, &v.CreatedAt)
	return v, err
}
func (c *request) oauthApp(db reader, id string) (p.OAuthApp, error) {
	v, err := scanApp(db.QueryRowContext(c.ctx(), "SELECT "+appColumns+" FROM kit_fed_apps WHERE id=?", id))
	v.SignedEvents = c.s.federation().hasSSO(v.ID)
	return v, err
}
func oauthApps(c *request, _ p.Empty) (p.OAuthApps, error) {
	items, err := storage.List(c.ctx(), c.s.db, "SELECT "+appColumns+" FROM kit_fed_apps ORDER BY created_at DESC,id", nil, scanApp)
	for i := range items {
		items[i].SignedEvents = c.s.federation().hasSSO(items[i].ID)
	}
	return p.OAuthApps{Items: items}, err
}
func validRedirect(raw string, local bool) bool {
	if raw == "" || len(raw) > 2048 || strings.ContainsAny(raw, "#\\") || strings.IndexFunc(raw, unicode.IsSpace) >= 0 {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.String() != raw {
		return false
	}
	if u.Scheme != "https" && !(local && u.Scheme == "http" && (net.ParseIP(u.Hostname()).IsLoopback() || u.Hostname() == "localhost")) {
		return false
	}
	q, err := url.ParseQuery(u.RawQuery)
	return err == nil && !q.Has("code") && !q.Has("state") && !q.Has("error")
}

func (c *request) checkApp(in p.OAuthAppChange) error {
	if err := c.confirmedLogin(); err != nil {
		return err
	}
	if in.Name == "" || strings.TrimSpace(in.Name) != in.Name || utf8.RuneCountInString(in.Name) > 80 || strings.IndexFunc(in.Name, unicode.IsControl) >= 0 ||
		!validRedirect(in.RedirectURI, c.s.cfg.Local) || in.Scope != "profile" && in.Scope != "profile email" {
		return fail(400, "invalid_app", "请检查应用名称、回调地址和授权范围")
	}
	return nil
}
func createOAuthApp(c *request, in p.OAuthAppChange) (p.OAuthAppSecret, error) {
	if err := c.checkApp(in); err != nil {
		return p.OAuthAppSecret{}, err
	}
	out := p.OAuthAppSecret{ID: identity.ID(), Secret: random(32)}
	return mutate(c, nil, out.ID, func(tx *sql.Tx) (p.OAuthAppSecret, error) {
		_, err := tx.ExecContext(c.ctx(), `INSERT INTO kit_fed_apps(id,name,redirect_uri,scope,enabled,revision,created_at,secret_hash) VALUES(?,?,?,?,?,1,?,?)`,
			out.ID, in.Name, in.RedirectURI, in.Scope, in.Enabled, c.now(), identity.Digest(out.Secret))
		return out, err
	})
}
func saveOAuthApp(c *request, in p.OAuthAppChange) (p.OAuthApp, error) {
	if err := c.checkApp(in); err != nil {
		return p.OAuthApp{}, err
	}
	id := c.path("id")
	return mutate(c, nil, id, func(tx *sql.Tx) (p.OAuthApp, error) {
		if err := identity.Updated(tx.ExecContext(c.ctx(), `UPDATE kit_fed_apps SET name=?,redirect_uri=?,scope=?,enabled=?,revision=revision+1 WHERE id=? AND revision=?`,
			in.Name, in.RedirectURI, in.Scope, in.Enabled, id, in.Revision)); err != nil {
			return p.OAuthApp{}, err
		}
		if _, err := tx.ExecContext(c.ctx(), "DELETE FROM kit_fed_external WHERE client_id=?", id); err != nil {
			return p.OAuthApp{}, err
		}
		return c.oauthApp(tx, id)
	})
}
func rotateOAuthApp(c *request, in p.Revision) (p.OAuthAppSecret, error) {
	if err := c.confirmedLogin(); err != nil {
		return p.OAuthAppSecret{}, err
	}
	out := p.OAuthAppSecret{ID: c.path("id"), Secret: random(32)}
	return mutate(c, nil, out.ID, func(tx *sql.Tx) (p.OAuthAppSecret, error) {
		if err := identity.Updated(tx.ExecContext(c.ctx(), "UPDATE kit_fed_apps SET secret_hash=?,revision=revision+1 WHERE id=? AND revision=?",
			identity.Digest(out.Secret), out.ID, in.Revision)); err != nil {
			return p.OAuthAppSecret{}, err
		}
		_, err := tx.ExecContext(c.ctx(), "DELETE FROM kit_fed_external WHERE client_id=?", out.ID)
		return out, err
	})
}
