package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/access"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func init() {
	registerModule(moduleSpec{Key: "organization", Title: "岗位与授权", Description: "管理岗位、扩展角色、临时授权和资源范围", Menus: []p.Menu{
		moduleMenu("organization", "kit_access", "岗位与用户组", "Positions & groups", "owner", 35),
		moduleMenu("grants", "kit_access", "授权管理", "Access grants", "owner", 45),
	}, Routes: []route{
		endpoint("HandoverPreview", "GET", "/handover/preview", "owner", "预览工作交接", previewHandover),
		endpoint("Handover", "POST", "/handover", "owner", "确认移交所选工作", applyHandover),
		endpoint("Handovers", "GET", "/handover", "owner", "交接记录", handovers),
		endpoint("OrgTeams", "GET", "/teams", "owner", "岗位与用户组", listTeams),
		endpoint("SaveOrgTeam", "PUT", "/teams/{key}", "owner", "保存成员与负责人", saveTeam),
		endpoint("DeleteOrgTeam", "DELETE", "/teams/{key}", "owner", "移除岗位或用户组", deleteTeam),
		endpoint("RoleGrants", "GET", "/access/grants", "owner", "授权来源和有效期", listGrants),
		endpoint("GrantRole", "POST", "/access/grants", "owner", "分配附加角色或设置角色继承", grantRole),
		endpoint("WithdrawGrant", "DELETE", "/access/grants/{id}", "owner", "撤销附加授权", withdrawGrant),
		endpoint("ResourceGrants", "GET", "/access/resources", "owner", "资源授权与可选操作", resourceGrants),
		endpoint("GrantableFiles", "GET", "/access/resources/files", "owner", "查找可授权的有效文件", grantableFiles),
		endpoint("GrantResource", "POST", "/access/resources", "owner", "对单项资源授权", grantResource),
		endpoint("RevokeResource", "DELETE", "/access/resources/{id}", "owner", "撤销单项资源授权", revokeResource),
		endpoint("RoleImpact", "GET", "/access/impact/{role}", "owner", "预览角色调整影响的在用账号", roleImpact),
		endpoint("OrgChanges", "GET", "/organization/history", "owner", "查看组织关系变更记录", orgChanges),
		endpoint("AccessPreview", "GET", "/access/preview/{id}", "owner", "查看账号权限及来源", previewGrants),
		endpoint("FieldRules", "GET", "/access/fields/{role}", "owner", "角色字段权限", fieldRules),
		endpoint("SaveFieldRules", "PUT", "/access/fields/{role}", "owner", "更新字段权限", saveFields),
		endpoint("CopyRole", "POST", "/roles/{key}/copy", "owner", "复制角色、数据范围与字段设置", copyRole),
	}, Setup: func(ctx context.Context, s *Server) error {
		return migrateModule(ctx, s, "organization", orgSchema, handoverSchema, relationsSchema, grantIndexSchema, resourceGrantSchema)
	}})
}

const orgSchema = `CREATE TABLE kit_teams(
 team_key VARCHAR(64) PRIMARY KEY,kind VARCHAR(32) NOT NULL,name VARCHAR(128) NOT NULL,unit_key VARCHAR(128),
 leader_id VARCHAR(128),enabled INTEGER NOT NULL,position INTEGER NOT NULL,revision BIGINT NOT NULL,
 FOREIGN KEY(unit_key) REFERENCES kit_units("key"),FOREIGN KEY(leader_id) REFERENCES users(id)
);
CREATE TABLE kit_team_members(
 team_key VARCHAR(64) NOT NULL,user_id VARCHAR(128) NOT NULL,PRIMARY KEY(team_key,user_id),
 FOREIGN KEY(team_key) REFERENCES kit_teams(team_key) ON DELETE CASCADE,FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE
);
CREATE INDEX kit_team_user ON kit_team_members(user_id,team_key);
CREATE TABLE kit_grants(
 id VARCHAR(64) PRIMARY KEY,subject_kind VARCHAR(32) NOT NULL,subject_id VARCHAR(128) NOT NULL,role_key VARCHAR(128) NOT NULL,
 starts BIGINT NOT NULL,ends BIGINT NOT NULL,unit_keys TEXT NOT NULL,reason VARCHAR(255) NOT NULL,
 UNIQUE(subject_kind,subject_id,role_key),FOREIGN KEY(role_key) REFERENCES kit_roles("key")
);
CREATE TABLE kit_fields(
 role_key VARCHAR(128) NOT NULL,field_key VARCHAR(32) NOT NULL,visibility VARCHAR(32) NOT NULL,
 editable INTEGER NOT NULL,can_export INTEGER NOT NULL,PRIMARY KEY(role_key,field_key),
 FOREIGN KEY(role_key) REFERENCES kit_roles("key") ON DELETE CASCADE
);`

const selectTeam = `SELECT team_key,kind,name,COALESCE(unit_key,''),COALESCE(leader_id,''),enabled,position,revision FROM kit_teams`

func scanTeam(row scanner) (v p.OrgTeam, e error) {
	v.Members = []string{}
	e = row.Scan(&v.Key, &v.Kind, &v.Name, &v.Unit, &v.Leader, &v.Enabled, &v.Position, &v.Revision)
	return
}
func listTeams(c *request, _ p.Empty) (out p.OrgTeams, err error) {
	out.Items, err = storage.List(c.ctx(), c.s.db, selectTeam+" ORDER BY position,team_key", nil, scanTeam)
	if err != nil {
		return
	}
	index := map[string]*p.OrgTeam{}
	for i, v := range out.Items {
		index[v.Key] = &out.Items[i]
	}
	members, e := c.s.db.QueryContext(c.ctx(), "SELECT team_key,user_id FROM kit_team_members ORDER BY team_key,user_id")
	if e != nil {
		return out, e
	}
	defer members.Close()
	for members.Next() {
		var k, u string
		if e = members.Scan(&k, &u); e != nil {
			return out, e
		}
		if v := index[k]; v != nil {
			v.Members = append(v.Members, u)
		}
	}
	return out, members.Err()
}
func saveTeam(c *request, v p.OrgTeam) (p.OrgTeam, error) {
	if !validKey(v.Key) || v.Key != c.path("key") || !slices.Contains([]string{"post", "group", "lead"}, v.Kind) || !textOK(v.Name, 90) || v.Revision < 0 || v.Position < 0 || v.Position > 100000 || len(v.Members) > 2000 || v.Kind == "lead" && (v.Unit == "" || v.Leader == "") {
		return v, bad("team")
	}
	if v.Leader != "" {
		v.Members = append(v.Members, v.Leader)
	}
	slices.Sort(v.Members)
	v.Members = slices.Compact(v.Members)
	return mutate(c, nil, v.Key, func(tx *sql.Tx) (p.OrgTeam, error) {
		if v.Unit != "" {
			var unit string
			if e := tx.QueryRowContext(c.ctx(), `SELECT "key" FROM kit_units WHERE "key"=? AND enabled=1`, v.Unit).Scan(&unit); e != nil {
				return v, bad("unit")
			}
		}
		if v.Kind == "lead" && v.Enabled {
			var n int
			if e := tx.QueryRowContext(c.ctx(), `SELECT count(*) FROM kit_teams WHERE kind='lead' AND unit_key=? AND team_key<>? AND enabled=1`, v.Unit, v.Key).Scan(&n); e != nil {
				return v, e
			}
			if n > 0 {
				return v, fail(409, "unit_leader", "该部门已有负责人")
			}
		}
		for part := range slices.Chunk(v.Members, 150) {
			args := make([]any, len(part))
			for i, id := range part {
				args[i] = id
			}
			var count int
			if e := tx.QueryRowContext(c.ctx(), "SELECT COUNT(*) FROM users WHERE disabled=0 AND id IN (?"+strings.Repeat(",?", len(args)-1)+")", args...).Scan(&count); e != nil {
				return v, e
			}
			if count != len(args) {
				return v, bad("members")
			}
		}
		if err := recordTeamMove(c, tx, v); err != nil {
			return v, err
		}
		var err error
		if v.Revision == 0 {
			err = revisionUpdated(tx.ExecContext(c.ctx(), `INSERT INTO kit_teams(team_key,kind,name,unit_key,leader_id,enabled,position,revision) VALUES(?,?,?,NULLIF(?,''),NULLIF(?,''),?,?,1)`, v.Key, v.Kind, v.Name, v.Unit, v.Leader, v.Enabled, v.Position))
		} else {
			err = revisionUpdated(tx.ExecContext(c.ctx(), `UPDATE kit_teams SET name=?,unit_key=NULLIF(?,''),leader_id=NULLIF(?,''),enabled=?,position=?,revision=revision+1 WHERE team_key=? AND kind=? AND revision=?`, v.Name, v.Unit, v.Leader, v.Enabled, v.Position, v.Key, v.Kind, v.Revision))
		}
		if err != nil {
			return v, err
		}
		if _, err = tx.ExecContext(c.ctx(), "DELETE FROM kit_team_members WHERE team_key=?", v.Key); err != nil {
			return v, err
		}
		for _, u := range v.Members {
			if _, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_team_members(team_key,user_id) VALUES(?,?)", v.Key, u); err != nil {
				return v, err
			}
		}
		v.Revision++
		return v, nil
	})
}
func deleteTeam(c *request, in p.Revision) (p.Empty, error) {
	key := c.path("key")
	return mutate(c, in, key, func(tx *sql.Tx) (p.Empty, error) {
		if e := recordTeamMove(c, tx, p.OrgTeam{Key: key, Revision: in.Revision}); e != nil {
			return p.Empty{}, e
		}
		if _, err := tx.ExecContext(c.ctx(), "DELETE FROM kit_grants WHERE subject_kind='team' AND subject_id=?", key); err != nil {
			return p.Empty{}, err
		}
		return p.Empty{}, identity.Updated(tx.ExecContext(c.ctx(), "DELETE FROM kit_teams WHERE team_key=? AND revision=?", key, in.Revision))
	})
}

const grantFields = "g.id,g.subject_kind,g.subject_id,g.role_key,g.starts,g.ends,g.unit_keys,g.reason"

func scanGrant(row scanner) (v p.RoleGrant, e error) {
	var data string
	if e = row.Scan(&v.ID, &v.Subject, &v.SubjectID, &v.Role, &v.Starts, &v.Ends, &data, &v.Reason); e == nil {
		e = json.Unmarshal([]byte(data), &v.Units)
	}
	return
}
func listGrants(c *request, in p.Page) (out p.RoleGrants, err error) {
	out.Items, out.Total, err = page(c, in, "SELECT "+grantFields+" FROM kit_grants g ORDER BY g.starts DESC,g.id", nil, scanGrant)
	return
}
func grantRole(c *request, v p.RoleGrant) (p.RoleGrant, error) {
	if v.Starts == 0 {
		v.Starts = c.now()
	}
	if v.Starts < 0 || v.Ends < 0 || v.Ends != 0 && (v.Ends <= c.now() || v.Ends <= v.Starts) || !textOK(v.SubjectID, 128) || !textOK(v.Reason, 240) || !validKey(v.Role) || v.Role == "admin" || len(v.Units) > 64 || v.Subject == "role" && len(v.Units) > 0 {
		return v, bad("grant")
	}
	v.ID = identity.ID()
	slices.Sort(v.Units)
	v.Units = append([]string{}, slices.Compact(v.Units)...)
	return mutate(c, v, v.ID, func(tx *sql.Tx) (p.RoleGrant, error) {
		var q string
		switch v.Subject {
		case "user":
			q = "SELECT id FROM users WHERE id=? AND disabled=0"
		case "role":
			if c.s.definition().builtin(v.SubjectID) {
				return v, denied
			}
			q = `SELECT "key" FROM kit_roles WHERE "key"=?`
			var cycle bool
			if err := tx.QueryRowContext(c.ctx(), `WITH RECURSIVE ancestors(role_key) AS (SELECT "key" FROM kit_roles WHERE "key"=? UNION SELECT g.role_key FROM kit_grants g JOIN ancestors a ON a.role_key=g.subject_id WHERE g.subject_kind='role') SELECT EXISTS(SELECT 1 FROM ancestors WHERE role_key=?)`, v.Role, v.SubjectID).Scan(&cycle); err != nil {
				return v, err
			}
			if cycle {
				return v, fail(409, "role_cycle", "这两个角色会相互继承")
			}
		case "team":
			q = "SELECT team_key FROM kit_teams WHERE team_key=? AND enabled=1"
		case "unit":
			q = `SELECT "key" FROM kit_units WHERE "key"=? AND enabled=1`
		default:
			return v, bad("subject")
		}
		var ref string
		if err := tx.QueryRowContext(c.ctx(), q, v.SubjectID).Scan(&ref); err != nil {
			return v, bad("subject")
		}
		role, err := scanRole(tx.QueryRowContext(c.ctx(), `SELECT * FROM kit_roles WHERE "key"=?`, v.Role))
		if err != nil {
			return v, err
		}
		if len(v.Units) > 0 {
			for _, perm := range c.s.definition().Permissions {
				if perm.Global && slices.Contains(role.Permissions, perm.Key) {
					return v, fail(400, "global_role", "包含全局功能的角色不能限定部门")
				}
			}
			for _, k := range v.Units {
				if err := tx.QueryRowContext(c.ctx(), `SELECT "key" FROM kit_units WHERE "key"=? AND enabled=1`, k).Scan(&ref); err != nil {
					return v, bad("unit")
				}
			}
		}
		_, err = tx.ExecContext(c.ctx(), "DELETE FROM kit_grants WHERE subject_kind=? AND subject_id=? AND role_key=? AND ends>0 AND ends<=?", v.Subject, v.SubjectID, v.Role, c.now())
		if err != nil {
			return v, err
		}
		err = revisionUpdated(tx.ExecContext(c.ctx(), "INSERT INTO kit_grants(id,subject_kind,subject_id,role_key,starts,ends,unit_keys,reason) VALUES(?,?,?,?,?,?,?,?)", v.ID, v.Subject, v.SubjectID, v.Role, v.Starts, v.Ends, encoded(v.Units), v.Reason))
		if err == identity.ErrRevision {
			return v, fail(409, "grant_exists", "该授权已存在，请先撤销原授权")
		}
		return v, err
	})
}
func withdrawGrant(c *request, _ p.Empty) (p.Empty, error) {
	id := c.path("id")
	return mutate(c, nil, id, func(tx *sql.Tx) (p.Empty, error) {
		return p.Empty{}, identity.Updated(tx.ExecContext(c.ctx(), "DELETE FROM kit_grants WHERE id=?", id))
	})
}

func (s *Server) resolveRoles(ctx context.Context, db reader, a access.Principal) (access.Principal, []p.RoleGrant, error) {
	if !s.cfg.active["organization"] || a.Owner {
		return a, []p.RoleGrant{}, nil
	}
	now := s.now()
	// 将授权来源连同附加部门限制一路传递，避免继承来的权限扩大原授权范围。
	query := `WITH RECURSIVE eligible AS (SELECT * FROM kit_grants WHERE starts<=? AND (ends=0 OR ends>?)),
 chain(link,root_id) AS (
 SELECT g.id,g.id FROM eligible g WHERE
 (g.subject_kind='user' AND g.subject_id=?) OR (g.subject_kind='role' AND g.subject_id=?) OR
 (g.subject_kind='unit' AND g.subject_id=? AND EXISTS(SELECT 1 FROM kit_units u WHERE u."key"=g.subject_id AND u.enabled=1)) OR
 (g.subject_kind='team' AND EXISTS(SELECT 1 FROM kit_team_members m JOIN kit_teams t ON m.team_key=t.team_key
 WHERE t.team_key=g.subject_id AND t.enabled=1 AND m.user_id=? AND (t.unit_key IS NULL OR EXISTS(SELECT 1 FROM kit_units u WHERE u."key"=t.unit_key AND u.enabled=1))))
 UNION SELECT next_role.id,c.root_id FROM chain c JOIN eligible parent_role ON parent_role.id=c.link
 JOIN eligible next_role ON next_role.subject_kind='role' AND next_role.subject_id=parent_role.role_key)
 SELECT ` + grantFields + `,origin.unit_keys,r.name,r.scope,r.permissions,r.revision FROM chain c JOIN kit_grants g ON g.id=c.link
 JOIN kit_grants origin ON origin.id=c.root_id JOIN kit_roles r ON r."key"=g.role_key ORDER BY g.id,c.root_id`
	rows, err := db.QueryContext(ctx, query, now, now, a.User.ID, a.Role.Key, a.User.Unit, a.User.ID)
	if err != nil {
		return a, nil, err
	}
	defer rows.Close()
	ids := []any{a.Role.Key}
	var extra []access.Assignment
	grants := []p.RoleGrant{}
	for rows.Next() {
		var g p.RoleGrant
		var role p.Role
		var raw, units, origin string
		if err = rows.Scan(&g.ID, &g.Subject, &g.SubjectID, &g.Role, &g.Starts, &g.Ends, &units, &g.Reason, &origin, &role.Name, &role.Scope, &raw, &role.Revision); err != nil {
			return a, nil, err
		}
		if json.Unmarshal([]byte(raw), &role.Permissions) != nil || json.Unmarshal([]byte(origin), &g.Units) != nil {
			return a, nil, denied
		}
		role.Key = g.Role
		if len(g.Units) > 0 {
			defs := s.definition().Permissions
			role.Permissions = slices.DeleteFunc(role.Permissions, func(k string) bool {
				return !slices.ContainsFunc(defs, func(v p.Permission) bool { return v.Key == k && !v.Global })
			})
		}
		grants = append(grants, g)
		extra = append(extra, access.Assignment{Role: role, Units: g.Units})
		if !slices.Contains(ids, any(role.Key)) {
			ids = append(ids, role.Key)
		}
	}
	if err = rows.Err(); err != nil {
		return a, nil, err
	}
	fields, err := storage.List(ctx, db, "SELECT role_key,field_key,visibility,editable,can_export FROM kit_fields WHERE role_key IN (?"+strings.Repeat(",?", len(ids)-1)+")", ids, scanField)
	if err != nil {
		return a, nil, err
	}
	a, err = s.policy.Combine(a, extra, fields)
	return a, grants, err
}
func previewGrants(c *request, _ p.Empty) (out p.AccessPreview, err error) {
	var owner bool
	id := c.path("id")
	if err = c.s.db.QueryRowContext(c.ctx(), "SELECT phone_key=? FROM users WHERE id=?", c.s.auth.OwnerKey(), id).Scan(&owner); err != nil {
		return
	}
	a, err := c.s.policy.Load(c.ctx(), c.s.db, identity.Session{UserID: id, Owner: owner})
	if err != nil {
		return out, err
	}
	a, out.Grants, err = c.s.resolveRoles(c.ctx(), c.s.db, a)
	if err != nil {
		return out, err
	}
	out.User, out.Role, out.Fields = a.User, a.Role, a.Fields()
	out.Actions = []p.ActionScope{}
	for _, key := range a.Role.Permissions {
		if mod := moduleByPermission[key]; mod == "" || c.s.cfg.active[mod] {
			out.Actions = append(out.Actions, a.EffectiveScope(key))
		}
	}
	return
}
func scanField(row scanner) (v p.FieldRule, e error) {
	e = row.Scan(&v.Role, &v.Field, &v.Mode, &v.Editable, &v.Export)
	return
}
func fieldRules(c *request, _ p.Empty) (out p.FieldRules, err error) {
	out.Items, err = storage.List(c.ctx(), c.s.db, "SELECT role_key,field_key,visibility,editable,can_export FROM kit_fields WHERE role_key=? ORDER BY field_key", []any{c.path("role")}, scanField)
	return
}
func saveFields(c *request, in p.FieldRules) (p.FieldRules, error) {
	key := c.path("role")
	if len(in.Items) > 4 || key == "admin" {
		return in, bad("role")
	}
	return mutate(c, in, key, func(tx *sql.Tx) (p.FieldRules, error) {
		var name string
		if err := tx.QueryRowContext(c.ctx(), `SELECT name FROM kit_roles WHERE "key"=?`, key).Scan(&name); err != nil {
			return in, err
		}
		if _, err := tx.ExecContext(c.ctx(), "DELETE FROM kit_fields WHERE role_key=?", key); err != nil {
			return in, err
		}
		for i, f := range in.Items {
			if !slices.Contains([]string{"email", "name", "phone", "account"}, f.Field) || !slices.Contains([]string{"hidden", "visible", "masked"}, f.Mode) {
				return in, bad("field")
			}
			in.Items[i].Role = key
			if _, err := tx.ExecContext(c.ctx(), "INSERT INTO kit_fields VALUES(?,?,?,?,?)", key, f.Field, f.Mode, f.Editable, f.Export); err != nil {
				return in, err
			}
		}
		return in, nil
	})
}
func copyRole(c *request, in p.CopyRole) (p.Role, error) {
	if !validKey(in.Key) || !textOK(in.Name, 80) || in.Key == "owner" {
		return p.Role{}, bad("role")
	}
	return mutate(c, in, in.Key, func(tx *sql.Tx) (p.Role, error) {
		v, err := scanRole(tx.QueryRowContext(c.ctx(), `SELECT * FROM kit_roles WHERE "key"=?`, c.path("key")))
		if err != nil {
			return v, err
		}
		v.Key, v.Name, v.Revision = in.Key, in.Name, 1
		if err := revisionUpdated(tx.ExecContext(c.ctx(), "INSERT INTO kit_roles VALUES(?,?,?,?,1)", v.Key, v.Name, v.Scope, encoded(v.Permissions))); err != nil {
			return v, err
		}
		_, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_fields SELECT ?,field_key,visibility,editable,can_export FROM kit_fields WHERE role_key=?", in.Key, c.path("key"))
		return v, err
	})
}
