package platform

import (
	"database/sql"
	"slices"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// 注销后保留原账号与历史主体的对应关系。独立于可选模块，关闭组织插件也不能重新启用。
const accountStatusSchema = `CREATE TABLE kit_account_closures(
 user_id VARCHAR(128) PRIMARY KEY,closed_by VARCHAR(128) NOT NULL,closed_at BIGINT NOT NULL,reason VARCHAR(255) NOT NULL,
 FOREIGN KEY(user_id) REFERENCES users(id)
);`

func (c *request) decorateClosures(out *p.Users) error {
	indices := map[string]int{}
	var ids []any
	for i, u := range out.Items {
		if !u.Disabled {
			continue
		}
		indices[u.ID] = i
		ids = append(ids, u.ID)
		out.Items[i].CanClose = c.session.Owner && !u.Owner && u.ID != c.login.UserID
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := c.s.db.QueryContext(c.ctx(), "SELECT user_id,closed_at FROM kit_account_closures WHERE user_id IN (?"+strings.Repeat(",?", len(ids)-1)+")", ids...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var at int64
		if err = rows.Scan(&id, &at); err != nil {
			return err
		}
		if i, ok := indices[id]; ok {
			out.Items[i].ClosedAt = at
			out.Items[i].CanClose = false
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if c.session.Owner && c.s.federation() != nil {
		err = c.s.db.QueryRowContext(c.ctx(), "SELECT EXISTS(SELECT 1 FROM kit_fed_mfa WHERE user_id=? AND confirmed=1)", c.login.UserID).Scan(&out.CloseOTP)
	}
	return err
}

func (c *request) rejectClosed(tx *sql.Tx, id string) error {
	var closed bool
	if err := tx.QueryRowContext(c.ctx(), "SELECT EXISTS(SELECT 1 FROM kit_account_closures WHERE user_id=?)", id).Scan(&closed); err != nil {
		return err
	}
	if closed {
		return fail(409, "account_closed", "账号已注销，无法重新启用")
	}
	return nil
}

func closeAccount(c *request, in p.CloseAccount) (p.Empty, error) {
	id := c.path("id")
	if id == "" || in.Confirm != id || in.Revision < 1 || !textOK(in.Reason, 220) || in.OTP != "" && len(in.OTP) != 6 {
		return p.Empty{}, bad("confirmation")
	}
	if c.s.embedded || id == c.login.UserID {
		return p.Empty{}, denied
	}
	return mutate(c, nil, id, func(tx *sql.Tx) (out p.Empty, err error) {
		ctx := c.ctx()
		u, err := c.user(tx, id)
		if err != nil {
			return out, err
		}
		if u.Owner {
			return out, denied
		}
		if err = c.rejectClosed(tx, id); err != nil {
			return out, err
		}
		if u.Revision != in.Revision {
			return out, conflict
		}
		if !u.Disabled {
			return out, fail(409, "account_active", "请先停用账号，再确认注销")
		}
		modules, err := storage.List(ctx, tx, "SELECT module FROM kit_migrations WHERE version=1", nil, scanOxsID)
		if err != nil {
			return out, err
		}
		has := func(key string) bool { return slices.Contains(modules, "kit."+key) }
		// 即使相关模块本次没有启用，仍然检查已存在的工作归属。
		for _, check := range []struct{ key, query, title string }{
			{"organization", "SELECT 1 FROM kit_teams WHERE leader_id=?", "部门或小组负责人"},
			{"tickets", "SELECT 1 FROM kit_tickets WHERE agent=? AND state NOT IN ('closed','resolved')", "未完成的工单"},
			{"articles", "SELECT 1 FROM kit_articles WHERE author=? AND state<>'recycled'", "文章"},
			{"designer", "SELECT 1 FROM kit_designer_docs WHERE author_id=?", "表单或报表"},
		} {
			if !has(check.key) {
				continue
			}
			var pending bool
			if err = tx.QueryRowContext(ctx, "SELECT EXISTS("+check.query+")", id).Scan(&pending); err != nil {
				return out, err
			}
			if pending {
				return out, fail(409, "handover_required", "请先移交"+check.title)
			}
		}
		if c.s.federation() != nil {
			if err = c.verifyFactor(tx, c.login.UserID, in.OTP, false); err != nil {
				return out, err
			}
		} else if has("federation") {
			if err = c.loginChecks("").Before(tx, c.login.UserID); err != nil {
				return out, err
			}
		}
		if err = identity.Updated(tx.ExecContext(ctx, "UPDATE users SET role='user',revision=revision+1 WHERE id=? AND disabled=1 AND revision=?", id, u.Revision)); err != nil {
			return out, err
		}
		queries := []string{"DELETE FROM kit_avatars WHERE user_id=?", "DELETE FROM sessions WHERE user_id=?", "UPDATE kit_profiles SET unit=NULL,role_key=NULL WHERE user_id=?"}
		if has("apikeys") {
			queries = append(queries, "UPDATE kit_credentials SET revoked=1,revision=revision+1 WHERE user_id=? AND revoked=0")
		}
		if has("organization") {
			queries = append(queries,
				"UPDATE kit_teams SET revision=revision+1 WHERE team_key IN(SELECT team_key FROM kit_team_members WHERE user_id=?)",
				"DELETE FROM kit_team_members WHERE user_id=?", "DELETE FROM kit_grants WHERE subject_kind='user' AND subject_id=?")
		}
		for _, q := range queries {
			if _, err = tx.ExecContext(ctx, q, id); err != nil {
				return out, err
			}
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO kit_account_closures(user_id,closed_by,closed_at,reason) VALUES(?,?,?,?)", id, c.login.UserID, c.now(), strings.TrimSpace(in.Reason))
		return out, err
	})
}
