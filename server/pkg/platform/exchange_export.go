package platform

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"hash"
	"io"
	"slices"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/access"
	"github.com/Awuqing/YiSurKit/server/pkg/exchange"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

var exchangeSources = map[string]map[string]string{
	"users": {"id": "u.id", "name": "u.name", "phone": "u.phone", "email": "u.email", "account": "u.account", "disabled": "u.disabled", "unit": "u.unit", "role": "u.role", "revision": "u.revision", "createdAt": "u.created_at"},
	"units": {"key": `u."key"`, "name": "u.name", "parent": "u.parent", "position": "u.position", "enabled": "u.enabled", "revision": "u.revision"},
}

// 仅允许静态字段映射。预览和实际查询使用同一个构造器，筛选参数始终单独绑定。
func exportQuery(actor access.Principal, plan p.ExchangePlan) (string, []any, error) {
	if !exchange.Format(plan.Format) || plan.Keyword != "" && !textOK(plan.Keyword, 80) || plan.Unit != "" && !validKey(plan.Unit) || !slices.Contains([]string{"", "enabled", "disabled"}, plan.Status) {
		return "", nil, bad("filter")
	}
	if err := exchange.Validate(plan.Resource, plan.Columns, nil, false); err != nil {
		return "", nil, exchangeFailure(err)
	}
	if _, err := exchangeAccess(actor, plan.Resource, "export", plan.Columns); err != nil {
		return "", nil, err
	}
	source := exchangeSources[plan.Resource]
	fields := make([]string, 0, len(plan.Columns))
	for _, col := range plan.Columns {
		fields = append(fields, source[col.Key])
	}
	from, where, key, unit := "kit_units u", "1=1", source["key"], "u.parent"
	active, inactive := "u.enabled=1", "u.enabled=0"
	var args []any
	if plan.Resource == "users" {
		from, key, unit = "kit_accounts u", source["id"], "u.unit"
		active, inactive = "u.disabled=0", "u.disabled=1"
		where, args = actor.For("users.read").Scope()
	}
	if plan.Keyword != "" {
		where += " AND (" + key + "=? OR replace(lower(u.name),lower(?),'')<>lower(u.name))"
		args = append(args, plan.Keyword, plan.Keyword)
	}
	if plan.Unit != "" {
		where += " AND " + unit + "=?"
		args = append(args, plan.Unit)
	}
	switch plan.Status {
	case "enabled":
		where += " AND " + active
	case "disabled":
		where += " AND " + inactive
	}
	order := key
	if plan.Sort != "" {
		order = source[plan.Sort]
		if order == "" {
			return "", nil, bad("sort")
		}
		for _, rule := range actor.Fields() {
			if rule.Field == plan.Sort && (!rule.Export || rule.Mode == "hidden") {
				return "", nil, denied
			}
		}
	}
	tie := order != key
	if plan.Desc {
		order += " DESC"
	}
	if tie {
		order += "," + key
	}
	return "SELECT " + strings.Join(fields, ",") + " FROM " + from + " WHERE " + where + " ORDER BY " + order, args, nil
}

func exportCells(row scanner, actor access.Principal, plan p.ExchangePlan) ([]string, error) {
	raw := make([]sql.NullString, len(plan.Columns))
	dst := make([]any, len(raw))
	for i := range raw {
		dst[i] = &raw[i]
	}
	if e := row.Scan(dst...); e != nil {
		return nil, e
	}
	var user p.User
	values := make([]string, len(raw))
	personal := map[string]*string{"phone": &user.Phone, "name": &user.Name, "account": &user.Account, "email": &user.Email}
	for i, col := range plan.Columns {
		value := raw[i].String
		if col.Key == "enabled" || col.Key == "disabled" {
			if value == "1" || value == "true" {
				value = "true"
			} else {
				value = "false"
			}
		}
		values[i] = value
		if v := personal[col.Key]; v != nil {
			*v = value
		}
	}
	if plan.Resource == "users" {
		actor.ProtectUser(&user, true)
	}
	for i, col := range plan.Columns {
		if v := personal[col.Key]; v != nil {
			values[i] = *v
		}
		values[i] = exchange.Convert(values[i], col.Transform)
	}
	return values, nil
}

func (x *exchangeStore) export(c *request, job *p.ExchangeJob, spec exchangeSpec, dst io.Writer) error {
	q, args, err := exportQuery(c.actor, spec.Plan)
	if err != nil {
		return err
	}
	ctx := c.ctx()
	if err = x.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM ("+q+") exchange_rows", args...).Scan(&job.Rows); err != nil {
		return err
	}
	if job.Rows > exchange.MaxExport {
		return exchange.ErrLimit
	}
	var headers []string
	for _, col := range spec.Plan.Columns {
		headers = append(headers, col.Header)
	}
	return exchange.Write(dst, job.Format, headers, func(emit func([]string) error) error {
		for job.Done < job.Rows {
			if err := x.verify(c, x.db, *job, spec); err != nil {
				return err
			}
			batch := min(500, job.Rows-job.Done)
			rows, err := storage.List(ctx, x.db, q+" LIMIT ? OFFSET ?", append(args[:len(args):len(args)], batch, job.Done), func(row scanner) ([]string, error) { return exportCells(row, c.actor, spec.Plan) })
			if err != nil {
				return err
			}
			if len(rows) != batch {
				return conflict
			}
			for _, values := range rows {
				if err = emit(values); err != nil {
					return err
				}
			}
			job.Done += batch
			if err = exchangeProgress(ctx, x.db, *job); err != nil {
				return err
			}
		}
		return nil
	})
}

// 流式输出只保留当前 256 KiB，完成前下载入口不可见。
type exchangeResult struct {
	x      *exchangeStore
	ctx    context.Context
	id     string
	buffer []byte
	next   int
	size   int64
	digest hash.Hash
}

func (x *exchangeStore) writer(ctx context.Context, id string) *exchangeResult {
	return &exchangeResult{x: x, ctx: ctx, id: id, buffer: make([]byte, 0, exchange.Chunk), digest: sha256.New()}
}
func (w *exchangeResult) Write(data []byte) (int, error) {
	if w.size+int64(len(data)) > exchange.MaxResult {
		return 0, exchange.ErrLimit
	}
	original := len(data)
	w.digest.Write(data)
	w.size += int64(original)
	for len(data) > 0 {
		n := min(exchange.Chunk-len(w.buffer), len(data))
		w.buffer = append(w.buffer, data[:n]...)
		data = data[n:]
		if len(w.buffer) == exchange.Chunk {
			if err := w.flush(); err != nil {
				return original - len(data), err
			}
		}
	}
	return original, nil
}
func (w *exchangeResult) flush() error {
	if len(w.buffer) == 0 {
		return nil
	}
	text, err := w.x.box.Seal(w.buffer, exchangePartRef(w.id, "out", w.next))
	if err != nil {
		return err
	}
	if _, err = w.x.db.ExecContext(w.ctx, "INSERT INTO kit_exchange_parts(job_id,part_kind,part_index,sealed_bytes) VALUES(?,'out',?,?)", w.id, w.next, text); err != nil {
		return err
	}
	w.next++
	w.buffer = w.buffer[:0]
	return nil
}
func (w *exchangeResult) complete(job *p.ExchangeJob) error {
	if err := w.flush(); err != nil {
		return err
	}
	job.ResultSize = w.size
	if w.size > 0 {
		job.ResultDigest = hex.EncodeToString(w.digest.Sum(nil))
	}
	return nil
}
