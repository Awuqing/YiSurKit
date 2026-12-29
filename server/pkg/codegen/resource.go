package codegen

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// Migrations 由编译模块嵌入。开发期还未重新构建时，使用相同模板渲染当前方言。
type Migrations struct{ SQLite, MySQL, Postgres string }

func Prepare(ctx context.Context, db *sql.DB, spec Spec, files Migrations) error {
	if err := Validate(spec); err != nil {
		return err
	}
	d, err := storage.DialectOf(db)
	if err != nil {
		return err
	}
	if spec.Table != "" {
		return CheckBinding(ctx, db, spec.Table, spec.Fields)
	}
	var sqlText, file string
	switch d {
	case storage.SQLite:
		sqlText, file = files.SQLite, "migration.sql"
	case storage.MySQL:
		sqlText, file = files.MySQL, "migration.mysql.sql"
	case storage.PostgreSQL:
		sqlText, file = files.Postgres, "migration.postgres.sql"
	default:
		return storage.ErrOptions
	}
	m := describe(spec)
	if files == (Migrations{}) {
		sqlText, err = migrationText(file, m)
		if err != nil {
			return err
		}
	}
	return migrateColumns(ctx, db, m, sqlText)
}

// ResolveScope 仅由已认证的宿主提供。原表没有归属列，必须具备全部数据范围。
type ResolveScope func(*http.Request) (userID, unit, scope string, ok bool)
type resource struct {
	db                                                                  *sql.DB
	dialect                                                             storage.Dialect
	resolve                                                             ResolveScope
	columns                                                             []column
	bound                                                               bool
	unitKey, table, selectRows, projection, assignments, params, filter string
	searchCount                                                         int
}
type access struct {
	owner, unit, where string
	args               []any
}
type failure struct {
	status int
	code   string
}

func (e failure) Error() string { return e.code }

var badInput = failure{400, "invalid_input"}
var conflict = failure{409, "record_conflict"}
var incompatible = failure{422, "incompatible_record"}
var forbidden = failure{403, "forbidden"}

// 标识符必须经过模型和元数据校验。用户提供的查询值始终走占位符。
func (h *resource) queries(m model) error {
	d := h.dialect
	table, err := d.Identifier(m.Table)
	if err != nil {
		return err
	}
	h.unitKey, err = d.Identifier("key")
	if err != nil {
		return err
	}
	if h.bound {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := CheckBinding(ctx, h.db, m.Spec.Table, m.Spec.Fields); err != nil {
			return err
		}
		switch d {
		case storage.SQLite:
			table = "main." + table
		case storage.PostgreSQL:
			var schema string
			if err = h.db.QueryRowContext(ctx, "SELECT quote_ident(current_schema())").Scan(&schema); err != nil {
				return err
			}
			table = schema + "." + table
		}
	}
	h.table = table
	var names, assign, filters []string
	for _, c := range m.Columns {
		raw := c.Name
		if !h.bound {
			raw = "f_" + raw
		}
		name, err := d.Identifier(raw)
		if err != nil {
			return err
		}
		names = append(names, name)
		assign = append(assign, name+"=?")
		if !c.Searchable {
			continue
		}
		var term string
		switch d {
		case storage.MySQL:
			term = "instr(lower(CAST(" + name + " AS CHAR CHARACTER SET utf8mb4)) COLLATE utf8mb4_0900_bin,lower(CONVERT(? USING utf8mb4)))>0"
		case storage.PostgreSQL:
			if c.Kind == "boolean" {
				name = "CAST(" + name + " AS INTEGER)"
			}
			term = "strpos(lower(CAST(" + name + " AS TEXT)),lower(?))>0"
		default:
			term = "instr(lower(CAST(" + name + " AS TEXT)),lower(?))>0"
		}
		filters = append(filters, term)
	}
	h.projection = strings.Join(names, ",")
	h.params = strings.Repeat("?,", len(names)-1) + "?"
	h.assignments = strings.Join(assign, ",")
	h.searchCount = len(filters)
	h.filter = "(" + strings.Join(filters, " OR ") + ")"
	prefix := "SELECT id,"
	if !h.bound {
		prefix += "revision,created_at,updated_at,"
	}
	h.selectRows = prefix + h.projection + " FROM " + table
	return nil
}

func openResource(db *sql.DB, spec Spec) (*resource, model, error) {
	if err := Validate(spec); err != nil {
		return nil, model{}, err
	}
	d, err := storage.DialectOf(db)
	if err != nil {
		return nil, model{}, err
	}
	m := describe(spec)
	h := &resource{db: db, dialect: d, bound: spec.Table != "", columns: m.Columns}
	if err = h.queries(m); err != nil {
		return nil, model{}, err
	}
	return h, m, nil
}

// Register 是编译模块与本机即时预览的共同入口。浏览器不能指定处理函数或脚本。
func Register(mux *http.ServeMux, db *sql.DB, spec Spec, allow func(*http.Request, string) bool, resolve ResolveScope, links ...ResolveRelated) error {
	if mux == nil || db == nil || allow == nil || resolve == nil {
		return errors.New("mux, database, authorization and scope are required")
	}
	h, m, err := openResource(db, spec)
	if err != nil {
		return err
	}
	h.resolve = resolve
	bind := func(pattern, permission string, fn func(*http.Request, access) (any, error)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			var data any
			var err error
			if !allow(r, permission) {
				err = forbidden
			} else if a, e := h.scope(r); e != nil {
				err = e
			} else {
				data, err = fn(r, a)
			}
			if err != nil {
				var problem failure
				if errors.Is(err, sql.ErrNoRows) {
					problem = failure{404, "not_found"}
				} else if !errors.As(err, &problem) {
					problem = failure{500, "internal_error"}
				}
				w.WriteHeader(problem.status)
				data = map[string]string{"code": problem.code, "message": problem.code, "requestId": w.Header().Get("X-Request-ID")}
			}
			_ = json.NewEncoder(w).Encode(data)
		})
	}
	bind("GET "+m.Route, m.Permissions[0], h.list)
	view := Spec{Name: spec.Name, Title: spec.Title, Fields: spec.Fields, Relations: spec.Relations}
	if len(spec.Relations) > 0 {
		var load ResolveRelated
		if len(links) > 0 {
			load = links[0]
		}
		bind("GET "+m.Route+"/{id}/related/{relation}", m.Permissions[0], func(r *http.Request, a access) (any, error) { return h.related(r, a, spec, load) })
	}
	bind("GET "+m.Route+"/schema", m.Permissions[0], func(*http.Request, access) (any, error) { return view, nil })
	bind("GET "+m.Route+"/{id}", m.Permissions[0], h.detail)
	bind("POST "+m.Route, m.Permissions[1], h.change)
	bind("PUT "+m.Route+"/{id}", m.Permissions[2], h.change)
	bind("DELETE "+m.Route+"/{id}", m.Permissions[3], h.change)
	return nil
}

func (h *resource) scope(r *http.Request) (access, error) {
	owner, unit, mode, ok := h.resolve(r)
	if !ok {
		return access{}, forbidden
	}
	return h.readScope(owner, unit, mode)
}

func (h *resource) readScope(owner, unit, mode string) (access, error) {
	if owner == "" || h.bound && mode != "all" {
		return access{}, forbidden
	}
	if unit == "" && (mode == "unit" || mode == "tree") {
		mode = "self"
	}
	a := access{owner: owner, unit: unit}
	switch mode {
	case "all":
		a.where = "1=1"
	case "self":
		a.where = "owner_id=?"
		a.args = []any{owner}
	case "unit":
		a.where = "unit_key IN (SELECT " + h.unitKey + " FROM kit_units WHERE " + h.unitKey + "=? AND enabled=1)"
		a.args = []any{unit}
	case "tree":
		a.where = "unit_key IN (WITH RECURSIVE units(k) AS (SELECT " + h.unitKey + " FROM kit_units WHERE " + h.unitKey + "=? AND enabled=1 UNION SELECT u." + h.unitKey + " FROM kit_units u JOIN units t ON u.parent=t.k WHERE u.enabled=1) SELECT k FROM units)"
		a.args = []any{unit}
	default:
		return access{}, forbidden
	}
	if !h.bound {
		a.where = "revision>0 AND " + a.where
	}
	return a, nil
}
func number(s string, def, min, max int64) (int64, error) {
	if s == "" && def >= min {
		return def, nil
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < min || n > max {
		return 0, badInput
	}
	return n, nil
}
func (h *resource) list(r *http.Request, a access) (any, error) {
	q := r.URL.Query()
	limit, err := number(q.Get("limit"), 20, 1, 100)
	if err != nil {
		return nil, err
	}
	offset, err := number(q.Get("offset"), 0, 0, maxNumber)
	if err != nil {
		return nil, err
	}
	text := strings.TrimSpace(q.Get("q"))
	if utf8.RuneCountInString(text) > 256 || !utf8.ValidString(text) || strings.ContainsRune(text, 0) || int64(int(offset)) != offset {
		return nil, badInput
	}
	where := " WHERE " + a.where
	args := a.args
	clause, refs, e := h.referenceFilter(r.Context())
	if e != nil {
		return nil, e
	}
	where += clause
	args = append(args, refs...)
	if text != "" {
		if h.searchCount == 0 {
			return nil, badInput
		}
		where += " AND " + h.filter
		for range h.searchCount {
			args = append(args, text)
		}
	}
	where = h.dialect.Bind(where)
	items, total, err := storage.Page(r.Context(), h.db, h.dialect, "SELECT count(*) FROM "+h.table+where,
		h.selectRows+where+" ORDER BY id DESC", args, int(limit), int(offset), h.scan)
	out := map[string]any{"items": items, "total": total}
	if checks, ok := r.Context().Value(referenceKey{}).(referenceChecks); ok && len(checks.fields) > 0 {
		refs := make(map[string]string, len(checks.fields))
		for _, ref := range checks.fields {
			refs[ref.Field] = ref.Target
		}
		out["references"] = refs
	}
	return out, err
}
func (h *resource) read(ctx context.Context, db storage.Reader, id int64, a access, lock bool) (record, error) {
	q := h.selectRows + " WHERE id=? AND " + a.where
	if lock && h.dialect != storage.SQLite {
		q += " FOR UPDATE"
	}
	return h.scan(db.QueryRowContext(ctx, h.dialect.Bind(q), append([]any{id}, a.args...)...))
}
func (h *resource) detail(r *http.Request, a access) (any, error) {
	id, err := number(r.PathValue("id"), 0, 1, maxNumber)
	if err != nil {
		return nil, err
	}
	return h.read(r.Context(), h.db, id, a, false)
}

func (h *resource) insert(ctx context.Context, tx *sql.Tx, a access, values []any) (int64, error) {
	cols, params := h.projection, h.params
	if !h.bound {
		now := time.Now().Unix()
		cols = "owner_id,unit_key,created_at,updated_at," + cols
		params = "?,?,?,?," + params
		values = append([]any{a.owner, a.unit, now, now}, values...)
	}
	query := h.dialect.Bind("INSERT INTO " + h.table + " (" + cols + ") VALUES (" + params + ")")
	if h.dialect == storage.PostgreSQL {
		var id int64
		err := tx.QueryRowContext(ctx, query+" RETURNING id", values...).Scan(&id)
		return id, err
	}
	result, err := tx.ExecContext(ctx, query, values...)
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

func (h *resource) change(r *http.Request, a access) (any, error) {
	ctx := r.Context()
	var id, revision int64
	var values []any
	var err error
	if r.Method != http.MethodDelete {
		values, err = h.input(r)
		if err != nil {
			return nil, err
		}
		// 复用宿主的读取权限，先完成关联校验，再开启写事务，避免占用数据库连接等待关联请求。
		if err = h.checkReferences(ctx, values); err != nil {
			return nil, err
		}
	}
	if r.Method != http.MethodPost {
		id, err = number(r.PathValue("id"), 0, 1, maxNumber)
		if err != nil {
			return nil, err
		}
		revision, err = number(r.URL.Query().Get("revision"), 0, 1, maxNumber)
		if err != nil {
			return nil, err
		}
	}
	var out any
	err = storage.Write(ctx, h.db, func(tx *sql.Tx) error {
		var e error
		recycle, _ := ctx.Value(recycleKey{}).(Recycle)
		if r.Method == http.MethodPost {
			id, e = h.insert(ctx, tx, a, values)
			if e != nil {
				return e
			}
		} else {
			// 读锁与写入共用一次事务。SQLite 连接采用立即写事务。
			current, e := h.read(ctx, tx, id, a, true)
			if e != nil {
				return e
			}
			if current["revision"] != revision {
				return conflict
			}
			where := " WHERE id=? AND " + a.where
			match := append([]any{id}, a.args...)
			if !h.bound {
				where += " AND revision=?"
				match = append(match, revision)
			}
			query := "DELETE FROM " + h.table
			if !h.bound && r.Method == http.MethodDelete && recycle != nil {
				// 先按当前账号的数据范围锁定并核对版本，避免泄露不可见记录的回收状态。
				if err := recycle(tx, id, revision); err != nil {
					return err
				}
				query = "UPDATE " + h.table + " SET revision=0"
			}
			if r.Method == http.MethodPut {
				query = "UPDATE " + h.table + " SET " + h.assignments
				if !h.bound {
					query += ",revision=revision+1,updated_at=?"
					values = append(values, time.Now().Unix())
				}
			}
			result, e := tx.ExecContext(ctx, h.dialect.Bind(query+where), append(values, match...)...)
			if e != nil {
				return e
			}
			n, e := result.RowsAffected()
			if e != nil {
				return e
			}
			// MySQL 对未改变内容的原表更新可能返回 0，已在锁内校验过当前版本。
			if n != 1 && !(h.bound && h.dialect == storage.MySQL && r.Method == http.MethodPut && n == 0) {
				return conflict
			}
			if r.Method == http.MethodDelete {
				out = struct{}{}
				return nil
			}
		}
		out, e = h.read(ctx, tx, id, a, false)
		return e
	})
	if storage.IsUniqueViolation(err) {
		return nil, conflict
	}
	return out, err
}
