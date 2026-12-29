package platform

import (
	"database/sql"
	"slices"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const relationsSchema = `CREATE TABLE kit_org_history(
 id VARCHAR(64) PRIMARY KEY,member_id VARCHAR(128) NOT NULL,kind VARCHAR(32) NOT NULL,
 before_label TEXT NOT NULL,after_label TEXT NOT NULL,actor VARCHAR(128) NOT NULL,created_at BIGINT NOT NULL
);
CREATE INDEX kit_org_user ON kit_org_history(member_id,created_at,id);
CREATE INDEX kit_org_time ON kit_org_history(created_at,id);`

func addOrgChange(c *request, tx *sql.Tx, user, kind, before, after string) error {
	if before == after {
		return nil
	}
	_, e := tx.ExecContext(c.ctx(), "INSERT INTO kit_org_history VALUES(?,?,?,?,?,?,?)", identity.ID(), user, kind, before, after, c.login.UserID, c.now())
	return e
}
func changeLabels(a, b, idA, idB string) (string, string) {
	if a == b {
		return a + " (" + idA + ")", b + " (" + idB + ")"
	}
	return a, b
}
func recordAccessMove(c *request, tx *sql.Tx, before, after p.User) error {
	if before.Unit != after.Unit {
		a, b := changeLabels(before.UnitName, after.UnitName, before.Unit, after.Unit)
		if e := addOrgChange(c, tx, after.ID, "unit", a, b); e != nil {
			return e
		}
	}
	if before.Role != after.Role {
		a, b := changeLabels(before.RoleName, after.RoleName, before.Role, after.Role)
		return addOrgChange(c, tx, after.ID, "role", a, b)
	}
	return nil
}
func recordTeamMove(c *request, tx *sql.Tx, next p.OrgTeam) error {
	previous := map[string]string{}
	kind := next.Kind
	if next.Revision > 0 {
		team, err := scanTeam(tx.QueryRowContext(c.ctx(), selectTeam+" WHERE team_key=? AND revision=?", next.Key, next.Revision))
		if err != nil {
			return identity.ErrRevision
		}
		kind = team.Kind
		members, err := storage.List(c.ctx(), tx, "SELECT user_id FROM kit_team_members WHERE team_key=?", []any{next.Key}, func(row scanner) (id string, e error) { e = row.Scan(&id); return })
		if err != nil {
			return err
		}
		for _, id := range members {
			previous[id] = teamLabel(id, team)
		}
	}
	type entry struct{ user, from, to string }
	var changes []entry
	for _, id := range next.Members {
		if a, b := previous[id], teamLabel(id, next); a != b {
			changes = append(changes, entry{id, a, b})
		}
		delete(previous, id)
	}
	for id, prior := range previous {
		changes = append(changes, entry{id, prior, ""})
	}
	const row = "(?,?,?,?,?,?,?)"
	now := c.now()
	for chunk := range slices.Chunk(changes, 100) {
		args := make([]any, 0, len(chunk)*7)
		for _, v := range chunk {
			args = append(args, identity.ID(), v.user, kind, v.from, v.to, c.login.UserID, now)
		}
		if _, err := tx.ExecContext(c.ctx(), "INSERT INTO kit_org_history VALUES"+row+strings.Repeat(","+row, len(chunk)-1), args...); err != nil {
			return err
		}
	}
	return nil
}
func teamLabel(id string, team p.OrgTeam) string {
	label := team.Name
	if team.Unit != "" {
		label += " · " + team.Unit
	}
	if team.Leader == id {
		label += " · 负责人"
	}
	if !team.Enabled {
		label += " · 已停用"
	}
	return label
}

func orgChanges(c *request, in p.OrgChangeFilter) (out p.OrgChanges, err error) {
	q := `SELECT h.id,h.member_id,u.display_name,h.kind,h.before_label,h.after_label,a.display_name AS editor_name,h.created_at FROM kit_org_history h
JOIN users u ON u.id=h.member_id JOIN users a ON a.id=h.actor`
	var args []any
	if in.UserID != "" {
		q += " WHERE h.member_id=?"
		args = append(args, in.UserID)
	}
	out.Items, out.Total, err = page(c, in.Page, q+" ORDER BY h.created_at DESC,h.id DESC", args, func(row scanner) (v p.OrgChange, e error) {
		e = row.Scan(&v.ID, &v.Member, &v.Name, &v.Kind, &v.Before, &v.After, &v.Editor, &v.At)
		return
	})
	return
}

// 从目标角色沿继承关系向上回溯。按账号去重，不加载整个用户目录。
func roleImpact(c *request, in p.Page) (out p.RoleImpact, err error) {
	key := c.path("role")
	if !validKey(key) {
		return out, bad("role")
	}
	role, err := scanRole(c.s.db.QueryRowContext(c.ctx(), `SELECT * FROM kit_roles WHERE "key"=?`, key))
	if err != nil {
		return out, err
	}
	q := `WITH RECURSIVE eligible AS (
      SELECT * FROM kit_grants WHERE starts<=? AND (ends=0 OR ends>?)
    ), roles_in_scope(role_key) AS (
      SELECT "key" FROM kit_roles WHERE "key"=?
      UNION SELECT g.subject_id FROM eligible g JOIN roles_in_scope r ON r.role_key=g.role_key WHERE g.subject_kind='role'
    )
    SELECT u.id,u.name,COALESCE(d.name,''),u.role=? FROM kit_accounts u LEFT JOIN kit_units d ON d."key"=u.unit
    WHERE u.disabled=0 AND (u.role IN (SELECT role_key FROM roles_in_scope) OR EXISTS(
      SELECT 1 FROM eligible g JOIN roles_in_scope r ON r.role_key=g.role_key WHERE
        (g.subject_kind='user' AND g.subject_id=u.id) OR
        (g.subject_kind='unit' AND g.subject_id=u.unit AND d.enabled=1) OR
        (g.subject_kind='team' AND EXISTS(SELECT 1 FROM kit_team_members m JOIN kit_teams t ON t.team_key=m.team_key
          WHERE m.team_key=g.subject_id AND m.user_id=u.id AND t.enabled=1 AND
          (t.unit_key IS NULL OR EXISTS(SELECT 1 FROM kit_units f WHERE f."key"=t.unit_key AND f.enabled=1))))
    )) ORDER BY u.name,u.id`
	now := c.now()
	out.Items, out.Total, err = page(c, in, q, []any{now, now, role.Key, role.Key}, func(row scanner) (v p.ImpactedAccount, e error) {
		e = row.Scan(&v.UserID, &v.Name, &v.Unit, &v.Primary)
		return
	})
	return
}
