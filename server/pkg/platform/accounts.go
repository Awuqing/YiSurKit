package platform

import (
	"database/sql"
	"net/mail"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Awuqing/YiSurKit/server/pkg/access"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func textOK(value string, max int) bool {
	return strings.TrimSpace(value) != "" && utf8.RuneCountInString(value) <= max && !strings.ContainsAny(value, "\x00\r\n")
}
func emailOK(s string) bool {
	if s == "" {
		return true
	}
	v, err := mail.ParseAddress(s)
	return err == nil && s == v.Address && len(s) <= 254
}
func handleProfile(c *request, in p.Profile) (p.User, error) {
	id := c.session.User.ID
	if !c.actor.Editable("name") && in.Name != c.actor.User.Name || !c.actor.Editable("email") && in.Email != c.actor.User.Email {
		return p.User{}, denied
	}
	if !textOK(in.Name, 80) || !emailOK(in.Email) {
		return p.User{}, bad("profile")
	}
	return mutate(c, in, id, func(tx *sql.Tx) (p.User, error) {
		if err := identity.Updated(tx.ExecContext(c.ctx(), "UPDATE users SET display_name=?,revision=revision+1 WHERE id=? AND revision=?", in.Name, id, in.Revision)); err != nil {
			return p.User{}, err
		}
		if err := c.s.auth.EnsureProfile(c.ctx(), tx, id); err != nil {
			return p.User{}, err
		}
		if _, err := tx.ExecContext(c.ctx(), "UPDATE kit_profiles SET email=? WHERE user_id=?", in.Email, id); err != nil {
			return p.User{}, err
		}
		return c.user(tx, id)
	})
}

func handleUsers(c *request, in p.UsersQuery) (p.Users, error) {
	out, err := ListUsers(c.ctx(), c.s.db, c.actor, c.s.auth.OwnerKey(), in)
	if err == nil && !c.s.embedded {
		err = c.decorateClosures(&out)
	}
	return out, err
}
func handleCreateUser(c *request, in p.NewUser) (p.User, error) {
	if !identity.ValidPhone(in.Phone) || !textOK(in.Name, 80) || !emailOK(in.Email) || in.Unit != "" && !validKey(in.Unit) {
		return p.User{}, bad("user")
	}
	store := c.s.auth
	uid, e := store.Once(c.ctx(), c.session.User.ID, "system.create_user", c.r.Header.Get("Idempotency-Key"), in, func(tx *sql.Tx) (string, error) {
		if err := c.s.lockSystem(c.ctx(), tx); err != nil {
			return "", err
		}
		if err := c.authenticate(tx); err != nil {
			return "", err
		}
		if err := c.s.checkUser(c.ctx(), tx); err != nil {
			return "", err
		}
		key := store.PhoneKey(in.Phone)
		if key == store.OwnerKey() {
			return "", denied
		}
		var ok bool
		if err := tx.QueryRowContext(c.ctx(), `SELECT EXISTS(SELECT 1 FROM kit_roles WHERE "key"=?) AND (?='' OR EXISTS(SELECT 1 FROM kit_units WHERE "key"=? AND enabled=1))`, in.Role, in.Unit, in.Unit).Scan(&ok); err != nil {
			return "", err
		}
		if !ok {
			return "", bad("role/unit")
		}
		id, base, custom := identity.ID(), "user", in.Role
		if slices.Contains(c.s.definition().NativeRoles, in.Role) {
			base, custom = in.Role, ""
		}
		_, err := tx.ExecContext(c.ctx(), `INSERT INTO users(id,phone_key,masked_phone,display_name,role,created_at) VALUES(?,?,?,?,?,?)`, id, key, identity.Mask(in.Phone), in.Name, base, c.now())
		if storage.IsUniqueViolation(err) {
			return "", fail(409, "account_exists", "账号已存在")
		}
		if err != nil {
			return "", err
		}
		if _, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_profiles(user_id,unit,email,role_key) VALUES(?,nullif(?,''),?,nullif(?,''))", id, in.Unit, in.Email, custom); err != nil {
			return "", err
		}
		return id, c.audit(tx, c.login.UserID, id)
	})
	if e != nil {
		return p.User{}, e
	}
	if e = c.authenticate(c.s.db); e != nil {
		return p.User{}, e
	}
	return c.user(c.s.db, uid)
}
func handleChangeAccess(c *request, in p.AccessChange) (p.User, error) {
	id := c.path("id")
	return mutate(c, in, id, func(tx *sql.Tx) (p.User, error) {
		if !c.s.embedded {
			if err := c.rejectClosed(tx, id); err != nil {
				return p.User{}, err
			}
		}
		var before p.User
		if c.s.cfg.active["organization"] {
			v, err := c.user(tx, id)
			if err != nil {
				return p.User{}, err
			}
			before = v
		}
		if in.Contact != nil && (!textOK(in.Contact.Name, 80) || !emailOK(in.Contact.Email)) {
			return p.User{}, bad("profile")
		}
		if err := access.Change(c.ctx(), tx, c.s.auth, c.login.UserID, id, in.Role, &in.Unit, in.Disabled, in.Revision, c.s.definition().NativeRoles); err != nil {
			return p.User{}, err
		}
		if in.Contact != nil {
			if _, e := tx.ExecContext(c.ctx(), "UPDATE users SET display_name=? WHERE id=?", in.Contact.Name, id); e != nil {
				return p.User{}, e
			}
			if _, e := tx.ExecContext(c.ctx(), "UPDATE kit_profiles SET email=? WHERE user_id=?", in.Contact.Email, id); e != nil {
				return p.User{}, e
			}
		}
		out, err := c.user(tx, id)
		if err == nil && before.ID != "" {
			err = recordAccessMove(c, tx, before, out)
		}
		return out, err
	})
}
func handleRoles(c *request, in p.Page) (out p.Roles, err error) {
	out.Items, out.Total, err = page(c, in, `SELECT * FROM kit_roles ORDER BY "key"`, nil, scanRole)
	return
}
func handlePermissions(c *request, _ p.Empty) (p.Permissions, error) {
	d := c.s.definition()
	out := p.Permissions{Items: d.Permissions}
	for _, r := range d.Roles {
		out.Builtins = append(out.Builtins, r.Key)
	}
	return out, nil
}
func handleChangeRole(c *request, in p.RoleChange) (p.Role, error) {
	key := c.path("key")
	if !validKey(key) || !textOK(in.Name, 80) || !slices.Contains([]string{"self", "unit", "tree", "all"}, in.Scope) || in.Revision < 0 {
		return p.Role{}, bad("role")
	}
	d := c.s.definition()
	if d.builtin(key) || key == "owner" {
		return p.Role{}, denied
	}
	perms := map[string]p.Permission{}
	for _, k := range d.Permissions {
		perms[k.Key] = k
	}
	for _, k := range in.Permissions {
		def, ok := perms[k]
		if !ok || def.Global && in.Scope != "all" {
			return p.Role{}, bad("permissions/scope")
		}
	}
	if in.Permissions == nil {
		in.Permissions = []string{}
	}
	for _, base := range []string{"settings", "units"} {
		if slices.Contains(in.Permissions, base+".write") {
			in.Permissions = append(in.Permissions, base+".read")
		}
	}
	slices.Sort(in.Permissions)
	in.Permissions = slices.Compact(in.Permissions)
	return mutate(c, in, key, func(tx *sql.Tx) (p.Role, error) {
		var res sql.Result
		var err error
		if in.Revision == 0 {
			res, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_roles VALUES(?,?,?,?,1)", key, in.Name, in.Scope, encoded(in.Permissions))
		} else {
			res, err = tx.ExecContext(c.ctx(), `UPDATE kit_roles SET name=?,scope=?,permissions=?,revision=revision+1 WHERE "key"=? AND revision=?`, in.Name, in.Scope, encoded(in.Permissions), key, in.Revision)
		}
		if e := revisionUpdated(res, err); e != nil {
			return p.Role{}, e
		}
		if _, e := tx.ExecContext(c.ctx(), "DELETE FROM sessions WHERE user_id IN(SELECT id FROM kit_accounts WHERE role=?)", key); e != nil {
			return p.Role{}, e
		}
		return scanRole(tx.QueryRowContext(c.ctx(), `SELECT * FROM kit_roles WHERE "key"=?`, key))
	})
}
func handleDeleteRole(c *request, in p.Revision) (p.Empty, error) {
	key := c.path("key")
	if c.s.definition().builtin(key) {
		return p.Empty{}, denied
	}
	return mutate(c, in, key, func(tx *sql.Tx) (p.Empty, error) {
		if c.s.cfg.active["organization"] {
			var used bool
			if err := tx.QueryRowContext(c.ctx(), "SELECT EXISTS(SELECT 1 FROM kit_grants WHERE role_key=? OR (subject_kind='role' AND subject_id=?)) OR EXISTS(SELECT 1 FROM kit_resource_grants WHERE subject_kind='role' AND subject_id=?)", key, key, key).Scan(&used); err != nil {
				return p.Empty{}, err
			}
			if used {
				return p.Empty{}, fail(409, "role_in_use", "请先撤销该角色的关联授权")
			}
		}
		err := identity.Updated(tx.ExecContext(c.ctx(), `DELETE FROM kit_roles WHERE "key"=? AND revision=? AND NOT EXISTS(SELECT 1 FROM kit_accounts WHERE role=?)`, key, in.Revision, key))
		if err == identity.ErrRevision {
			return p.Empty{}, fail(409, "role_in_use", "角色已被使用或已变更")
		}
		return p.Empty{}, err
	})
}
