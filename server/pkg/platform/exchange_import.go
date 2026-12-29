package platform

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"

	"github.com/Awuqing/YiSurKit/server/pkg/access"
	"github.com/Awuqing/YiSurKit/server/pkg/exchange"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

type exchangeRowError string

func (e exchangeRowError) Error() string { return string(e) }

const skipExchangeRow exchangeRowError = "跳过重复项"

var checkedExchange = errors.New("exchange: checked")

func (x *exchangeStore) importFile(c *request, job *p.ExchangeJob, spec exchangeSpec, dst io.Writer) error {
	ctx := c.ctx()
	data, e := x.source(ctx, x.db, job.ID, spec)
	if e != nil {
		return e
	}
	if err := exchange.Validate(job.Resource, spec.Plan.Columns, spec.Headers, true); err != nil {
		return err
	}
	headers := []string{"错误行号", "错误原因"}
	mapping := make([]int, len(spec.Plan.Columns))
	for i, col := range spec.Plan.Columns {
		mapping[i] = slices.Index(spec.Headers, col.Header)
		for _, f := range exchange.Fields(job.Resource) {
			if f.Key == col.Key {
				headers = append(headers, f.Label)
			}
		}
	}
	type problem struct {
		n      int
		reason string
		fields []string
	}
	var problems []problem
	seen := make(map[string]bool)
	process := func(tx *sql.Tx, rows []exchange.Row) error {
		if err := x.verify(c, tx, *job, spec); err != nil {
			return err
		}
		for _, row := range rows {
			mapped := make(map[string]string, len(mapping))
			for i, idx := range mapping {
				mapped[spec.Plan.Columns[i].Key] = row.Values[idx]
			}
			key := mapped["key"]
			if job.Resource == "users" {
				key = mapped["phone"]
			}
			var err error
			if _, err = tx.ExecContext(ctx, "SAVEPOINT kit_exchange_row"); err != nil {
				return err
			}
			switch {
			case key != "" && seen[key]:
				if spec.Duplicate == "skip" {
					err = skipExchangeRow
				} else {
					err = exchangeRowError("文件内存在重复标识")
				}
			case job.Resource == "users":
				err = c.importUser(tx, job.ID, spec.Duplicate, mapped)
			default:
				err = c.importUnit(tx, job.ID, spec.Duplicate, mapped)
			}
			if key != "" {
				seen[key] = true
			}
			if err != nil {
				if _, e := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT kit_exchange_row"); e != nil {
					return e
				}
				if errors.Is(err, skipExchangeRow) {
					job.Skipped++
				} else {
					reason := ""
					var rowErr exchangeRowError
					var f *failure
					switch {
					case errors.As(err, &rowErr):
						reason = rowErr.Error()
					case errors.As(err, &f):
						reason = f.message
					case errors.Is(err, identity.ErrForbidden):
						reason = "无法修改受保护的账号或权限"
					case errors.Is(err, identity.ErrRevision), storage.IsUniqueViolation(err):
						reason = "资料已变更或存在重复记录"
					default:
						return err
					}
					values := make([]string, len(mapping))
					for i, k := range mapping {
						values[i] = row.Values[k]
					}
					problems = append(problems, problem{row.Number, reason, values})
					job.Errors++
				}
			}
			if _, err = tx.ExecContext(ctx, "RELEASE SAVEPOINT kit_exchange_row"); err != nil {
				return err
			}
			job.Done++
		}
		if job.CheckOnly {
			return nil
		}
		return exchangeProgress(ctx, tx, *job)
	}
	read := func(dry *sql.Tx) error {
		batch := make([]exchange.Row, 0, 100)
		flush := func() error {
			if len(batch) == 0 {
				return nil
			}
			if dry != nil {
				return process(dry, batch)
			}
			committed := *job
			err := storage.Write(ctx, x.db, func(tx *sql.Tx) error {
				if err := x.lockSystem(ctx, tx); err != nil {
					return err
				}
				return process(tx, batch)
			})
			if err != nil {
				*job = committed
			}
			return err
		}
		_, err := exchange.Read(job.Format, data, func(row exchange.Row) error {
			batch = append(batch, row)
			if len(batch) < cap(batch) {
				return nil
			}
			err := flush()
			batch = batch[:0]
			return err
		})
		if err != nil {
			return err
		}
		return flush()
	}
	if job.CheckOnly {
		e = storage.Write(ctx, x.db, func(tx *sql.Tx) error {
			if err := x.lockSystem(ctx, tx); err != nil {
				return err
			}
			if err := read(tx); err != nil {
				return err
			}
			return checkedExchange
		})
		if !errors.Is(e, checkedExchange) {
			return e
		}
	} else if e = read(nil); e != nil {
		return e
	}
	if len(problems) == 0 {
		return nil
	}
	return exchange.Write(dst, job.Format, headers, func(emit func([]string) error) error {
		for _, v := range problems {
			if e := emit(append([]string{strconv.Itoa(v.n), v.reason}, v.fields...)); e != nil {
				return e
			}
		}
		return nil
	})
}

func duplicateExchange(policy, revision string, current int64) error {
	switch policy {
	case "skip":
		return skipExchangeRow
	case "update":
		if revision != strconv.FormatInt(current, 10) {
			return exchangeRowError("更新须填写当前版本号")
		}
		return nil
	default:
		return exchangeRowError("标识已存在，请核实重复处理规则")
	}
}

func (c *request) importUser(tx *sql.Tx, job, policy string, v map[string]string) error {
	ctx := c.ctx()
	phone, name, email, unit := v["phone"], v["name"], v["email"], v["unit"]
	if !identity.ValidPhone(phone) {
		return exchangeRowError("手机号格式无效，需要完整号码")
	}
	if !textOK(name, 80) || !emailOK(email) {
		return exchangeRowError("姓名或邮箱格式无效")
	}
	key := c.s.auth.PhoneKey(phone)
	if key == c.s.auth.OwnerKey() {
		return exchangeRowError("禁止导入初始管理员")
	}
	existing, e := scanUser(tx.QueryRowContext(ctx, "SELECT "+userFields+" FROM kit_accounts u WHERE u.phone_key=?", key), c.s.auth.OwnerKey())
	create := errors.Is(e, sql.ErrNoRows)
	if e != nil && !create {
		return e
	}
	if !create {
		if existing.ID == c.session.User.ID || existing.Owner || existing.Role != "user" || existing.Disabled {
			return exchangeRowError("只能更新启用的普通用户")
		}
		if err := duplicateExchange(policy, v["revision"], existing.Revision); err != nil {
			return err
		}
		if _, ok := v["email"]; !ok {
			email = existing.Email
		}
		if _, ok := v["unit"]; !ok {
			unit = existing.Unit
		}
	} else if v["revision"] != "" && v["revision"] != "0" {
		return exchangeRowError("新用户请留空版本号")
	}
	if unit != "" {
		var ok bool
		if !validKey(unit) {
			return exchangeRowError("部门编号无效")
		}
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM kit_units WHERE "key"=? AND enabled=1)`, unit).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return exchangeRowError("所属部门不存在或已停用")
		}
	}
	id := existing.ID
	var before map[string]string
	if create {
		if e = c.s.checkUser(ctx, tx); e != nil {
			return e
		}
		id = identity.ID()
		if _, e = tx.ExecContext(ctx, `INSERT INTO users(id,phone_key,masked_phone,display_name,role,created_at) VALUES(?,?,?,?,'user',?)`, id, key, identity.Mask(phone), name, c.now()); e != nil {
			return e
		}
		if _, e = tx.ExecContext(ctx, "INSERT INTO kit_profiles(user_id,unit,email) VALUES(?,nullif(?,''),?)", id, unit, email); e != nil {
			return e
		}
	} else {
		before = map[string]string{"phone": existing.Phone, "name": existing.Name, "email": existing.Email, "unit": existing.Unit}
		if existing.Unit != unit {
			if e = access.Change(ctx, tx, c.s.auth, c.session.User.ID, id, existing.Role, &unit, existing.Disabled, existing.Revision, c.s.definition().NativeRoles); e != nil {
				return e
			}
			if _, e = tx.ExecContext(ctx, "UPDATE users SET display_name=? WHERE id=?", name, id); e != nil {
				return e
			}
		} else if e = revisionUpdated(tx.ExecContext(ctx, "UPDATE users SET display_name=?,revision=revision+1 WHERE id=? AND revision=?", name, id, existing.Revision)); e != nil {
			return e
		}
		if e = c.s.auth.EnsureProfile(ctx, tx, id); e != nil {
			return e
		}
		if _, e = tx.ExecContext(ctx, "UPDATE kit_profiles SET email=? WHERE user_id=?", email, id); e != nil {
			return e
		}
	}
	return c.recordExchange(tx, job, "ImportUser", id, before, map[string]string{"phone": identity.Mask(phone), "name": name, "email": email, "unit": unit})
}

func (c *request) importUnit(tx *sql.Tx, job, policy string, v map[string]string) error {
	ctx := c.ctx()
	key, parent, name := v["key"], v["parent"], v["name"]
	if !validKey(key) || key == "root" || parent == "" || !validKey(parent) || !textOK(name, 80) {
		return exchangeRowError("请检查部门编号、名称和上级部门，根部门不可导入")
	}
	current, err := unitRow(tx.QueryRowContext(ctx, "SELECT "+unitFields+` FROM kit_units WHERE "key"=?`, key))
	create := errors.Is(err, sql.ErrNoRows)
	if err != nil && !create {
		return err
	}
	var before map[string]string
	position := current.Position
	if !create {
		if !current.Enabled {
			return exchangeRowError("停用部门不可通过导入修改")
		}
		if err = duplicateExchange(policy, v["revision"], current.Revision); err != nil {
			return err
		}
		before = map[string]string{"name": current.Name, "parent": current.Parent, "position": strconv.Itoa(current.Position)}
	} else if v["revision"] != "" && v["revision"] != "0" {
		return exchangeRowError("新部门请留空版本号")
	}
	if value := v["position"]; value != "" {
		position, err = strconv.Atoi(value)
		if err != nil || position < 0 || position > 99999 {
			return exchangeRowError("排序须为 0 到 99999 的整数")
		}
	}
	if e := checkParent(c, tx, "kit_units", key, parent, true); e != nil {
		var rejected *failure
		if errors.As(e, &rejected) {
			return exchangeRowError("上级部门不存在、已停用或层级无效，请先导入上级部门")
		}
		return e
	}
	if create {
		_, err = tx.ExecContext(ctx, `INSERT INTO kit_units("key",parent,name,position,enabled) VALUES(?,?,?,?,1)`, key, parent, name, position)
	} else {
		err = revisionUpdated(tx.ExecContext(ctx, `UPDATE kit_units SET parent=?,name=?,position=?,revision=revision+1 WHERE "key"=? AND revision=?`, parent, name, position, key, current.Revision))
	}
	if err != nil {
		return err
	}
	return c.recordExchange(tx, job, "ImportUnit", key, before, map[string]string{"name": name, "parent": parent, "position": fmt.Sprint(position)})
}
