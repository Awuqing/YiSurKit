package platform

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/exchange"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

const exchangeSelect = `SELECT id,actor,job_kind,resource_key,format_key,job_state,view_key,check_only,created_at,started_at,ended_at,
 expires_at,total_rows,done_rows,skip_rows,error_rows,failure,result_size,result_digest,revision FROM kit_exchange_jobs WHERE `

func scanExchange(row scanner) (v p.ExchangeJob, e error) {
	e = row.Scan(&v.ID, &v.Actor, &v.Kind, &v.Resource, &v.Format, &v.State, &v.View, &v.CheckOnly, &v.CreatedAt, &v.StartedAt, &v.EndedAt, &v.ExpiresAt, &v.Rows, &v.Done, &v.Skipped, &v.Errors, &v.Failure, &v.ResultSize, &v.ResultDigest, &v.Revision)
	return
}
func exchangeJobs(c *request, in p.ExchangeQuery) (out p.ExchangeJobs, err error) {
	if in.View == "" {
		in.View = "active"
	}
	if !slices.Contains([]string{"active", "archive", "trash"}, in.View) || in.To > 0 && in.To < in.From {
		return out, bad("view")
	}
	q := exchangeSelect + "actor=? AND view_key=?"
	args := []any{c.session.User.ID, in.View}
	for _, pair := range [][2]string{{"resource_key", in.Resource}, {"job_kind", in.Kind}, {"job_state", in.State}} {
		if pair[1] != "" {
			q += " AND " + pair[0] + "=?"
			args = append(args, pair[1])
		}
	}
	if in.From > 0 {
		q += " AND created_at>=?"
		args = append(args, in.From)
	}
	if in.To > 0 {
		q += " AND created_at<=?"
		args = append(args, in.To)
	}
	out.Items, out.Total, err = page(c, in.Page, q+" ORDER BY created_at DESC,id DESC", args, scanExchange)
	return
}

type exchangeSpec struct {
	p.ExchangeRequest
	Permission, Session, IP, Duplicate string
	Headers                            []string
}

func (x *exchangeStore) spec(ctx context.Context, db reader, id string) (exchangeSpec, error) {
	var v exchangeSpec
	var ciphertext string
	if e := db.QueryRowContext(ctx, "SELECT sealed_spec FROM kit_exchange_jobs WHERE id=?", id).Scan(&ciphertext); e != nil {
		return v, e
	}
	raw, e := x.box.Open(ciphertext, "job/"+id)
	if e != nil {
		return v, e
	}
	e = json.Unmarshal(raw, &v)
	return v, e
}
func (x *exchangeStore) sealSpec(id string, v exchangeSpec) (string, error) {
	return x.box.Seal([]byte(encoded(v)), "job/"+id)
}
func exchangeCreate(c *request, in p.ExchangeRequest) (p.ExchangeJob, error) {
	var zero p.ExchangeJob
	if !validExchangeKind(in.Kind) || !exchange.Format(in.Plan.Format) || len(exchange.Fields(in.Plan.Resource)) == 0 || in.Hours < 0 || in.Hours > 168 || len(in.Plan.Columns) > exchange.MaxColumns {
		return zero, bad("format")
	}
	if in.Hours == 0 {
		in.Hours = 24
	}
	state := "queued"
	if in.Kind == "import" {
		if _, e := hex.DecodeString(in.Digest); in.Size <= 0 || in.Size > exchange.MaxInput || e != nil || len(in.Digest) != 64 || strings.ToLower(in.Digest) != in.Digest {
			return zero, exchangeFailure(exchange.ErrLimit)
		}
		in.Plan = p.ExchangePlan{Resource: in.Plan.Resource, Format: in.Plan.Format}
		state = "uploading"
	} else {
		if _, _, e := exportQuery(c.actor, in.Plan); e != nil {
			return zero, e
		}
		in.Digest, in.Size = "", 0
	}
	if c.isBearer {
		return zero, denied
	}
	if e := c.limit("exchange:"+c.session.User.ID, 30, 60); e != nil {
		return zero, e
	}
	id := random(18)
	job, e := mutate(c, nil, id, func(tx *sql.Tx) (p.ExchangeJob, error) {
		uid := c.session.User.ID
		var n int
		if err := tx.QueryRowContext(c.ctx(), "SELECT COUNT(*) FROM kit_exchange_jobs WHERE actor=? AND job_state IN('uploading','queued','running')", uid).Scan(&n); err != nil {
			return zero, err
		}
		if n >= 8 {
			return zero, limited
		}
		stamp, err := exchangeAccess(c.actor, in.Plan.Resource, in.Kind, in.Plan.Columns)
		if err != nil {
			return zero, err
		}
		body, err := c.s.exchange().sealSpec(id, exchangeSpec{ExchangeRequest: in, Permission: stamp, IP: c.ip, Session: c.login.ID})
		if err != nil {
			return zero, err
		}
		now := c.now()
		_, err = tx.ExecContext(c.ctx(), `INSERT INTO kit_exchange_jobs(id,actor,job_kind,resource_key,format_key,job_state,created_at,expires_at,changed_at,sealed_spec)
   VALUES(?,?,?,?,?,?,?,?,?,?)`, id, uid, in.Kind, in.Plan.Resource, in.Plan.Format, state, now, now+3600, now, body)
		if err != nil {
			return zero, err
		}
		return scanExchange(tx.QueryRowContext(c.ctx(), exchangeSelect+"id=?", id))
	})
	if e == nil && state == "queued" {
		c.s.Wake()
	}
	return job, e
}
func exchangePartRef(id, kind string, index int) string {
	return "part/" + id + "/" + kind + "/" + strconv.Itoa(index)
}
func (x *exchangeStore) loadPart(ctx context.Context, db reader, id, kind string, index int) ([]byte, error) {
	var raw string
	err := db.QueryRowContext(ctx, "SELECT sealed_bytes FROM kit_exchange_parts WHERE job_id=? AND part_kind=? AND part_index=?", id, kind, index).Scan(&raw)
	if err != nil {
		return nil, err
	}
	return x.box.Open(raw, exchangePartRef(id, kind, index))
}
func (c *request) exchangeUploadSpec(db reader) (exchangeSpec, error) {
	var ok bool
	id := c.path("id")
	if err := db.QueryRowContext(c.ctx(), "SELECT EXISTS(SELECT 1 FROM kit_exchange_jobs WHERE id=? AND actor=? AND job_state='uploading' AND expires_at>?)", id, c.session.User.ID, c.now()).Scan(&ok); err != nil {
		return exchangeSpec{}, err
	}
	if !ok {
		return exchangeSpec{}, conflict
	}
	return c.s.exchange().spec(c.ctx(), db, id)
}
func exchangeUpload(c *request, in p.ExchangePart) (p.Empty, error) {
	id := c.path("id")
	x := c.s.exchange()
	return mutate(c, nil, id, func(tx *sql.Tx) (p.Empty, error) {
		var out p.Empty
		spec, e := c.exchangeUploadSpec(tx)
		if e != nil {
			return out, e
		}
		if in.Index < 0 || in.Index >= exchange.MaxInput/exchange.Chunk || len(in.Data) == 0 || len(in.Data) != min(exchange.Chunk, int(spec.Size)-in.Index*exchange.Chunk) {
			return out, bad("part")
		}
		current, e := x.loadPart(c.ctx(), tx, id, "in", in.Index)
		if e == nil {
			if !bytes.Equal(current, in.Data) {
				return out, conflict
			}
			return out, nil
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return out, e
		}
		body, e := x.box.Seal(in.Data, exchangePartRef(id, "in", in.Index))
		if e != nil {
			return out, e
		}
		_, e = tx.ExecContext(c.ctx(), "INSERT INTO kit_exchange_parts(job_id,part_kind,part_index,sealed_bytes) VALUES(?,'in',?,?)", id, in.Index, body)
		return out, e
	})
}
func (x *exchangeStore) source(ctx context.Context, db reader, id string, spec exchangeSpec) ([]byte, error) {
	data := make([]byte, 0, spec.Size)
	for i := 0; i*exchange.Chunk < int(spec.Size); i++ {
		b, e := x.loadPart(ctx, db, id, "in", i)
		if errors.Is(e, sql.ErrNoRows) {
			return nil, conflict
		}
		if e != nil {
			return nil, e
		}
		data = append(data, b...)
	}
	if int64(len(data)) != spec.Size || fmt.Sprintf("%x", sha256.Sum256(data)) != spec.Digest {
		return nil, fail(409, "exchange_checksum", "上传内容校验失败，请重新上传")
	}
	return data, nil
}
func exchangeHeaders(c *request, _ p.Empty) (p.ExchangeHeaders, error) {
	var out p.ExchangeHeaders
	x := c.s.exchange()
	id := c.path("id")
	spec, e := c.exchangeUploadSpec(x.db)
	if e != nil {
		return out, e
	}
	data, e := x.source(c.ctx(), x.db, id, spec)
	if e != nil {
		return out, e
	}
	out, e = exchange.Read(spec.Plan.Format, data, nil)
	if e != nil {
		return out, exchangeFailure(e)
	}
	if out.Rows == 0 {
		return out, fail(422, "exchange_empty", "文件没有待导入的数据行")
	}
	return mutate(c, nil, id, func(tx *sql.Tx) (p.ExchangeHeaders, error) {
		live, e := c.exchangeUploadSpec(tx)
		if e != nil {
			return out, e
		}
		live.Headers = out.Headers
		body, e := x.sealSpec(id, live)
		if e != nil {
			return out, e
		}
		_, e = tx.ExecContext(c.ctx(), "UPDATE kit_exchange_jobs SET total_rows=?,sealed_spec=? WHERE id=?", out.Rows, body, id)
		return out, e
	})
}
func exchangeSubmit(c *request, in p.ExchangeSubmit) (p.ExchangeJob, error) {
	var zero p.ExchangeJob
	if !slices.Contains([]string{"error", "skip", "update"}, in.Duplicate) || c.isBearer {
		return zero, bad("duplicate")
	}
	id := c.path("id")
	job, e := mutate(c, nil, id, func(tx *sql.Tx) (p.ExchangeJob, error) {
		v, err := c.exchangeUploadSpec(tx)
		if err != nil {
			return zero, err
		}
		if e := exchange.Validate(v.Plan.Resource, in.Columns, v.Headers, true); e != nil {
			return zero, exchangeFailure(e)
		}
		stamp, e := exchangeAccess(c.actor, v.Plan.Resource, "import", in.Columns)
		if e != nil {
			return zero, e
		}
		v.Plan.Columns, v.Duplicate = in.Columns, in.Duplicate
		v.Permission, v.IP, v.Session = stamp, c.ip, c.login.ID
		body, err := c.s.exchange().sealSpec(id, v)
		if err != nil {
			return zero, err
		}
		_, err = tx.ExecContext(c.ctx(), "UPDATE kit_exchange_jobs SET job_state='queued',check_only=CASE WHEN ? THEN 1 ELSE 0 END,sealed_spec=?,changed_at=?,revision=revision+1 WHERE id=?", in.CheckOnly, body, c.now(), id)
		if err != nil {
			return zero, err
		}
		return scanExchange(tx.QueryRowContext(c.ctx(), exchangeSelect+"id=?", id))
	})
	if e == nil {
		c.s.Wake()
	}
	return job, e
}
func exchangeDownload(c *request, in p.ExchangePartRequest) (p.ExchangePart, error) {
	id := c.path("id")
	x := c.s.exchange()
	return mutate(c, nil, id, func(tx *sql.Tx) (p.ExchangePart, error) {
		v := p.ExchangePart{Index: in.Index}
		job, _, e := c.authorizedExchangeResult(tx)
		if e != nil {
			return v, e
		}
		if in.Index < 0 || in.Index >= exchange.MaxResult/exchange.Chunk || int64(in.Index)*exchange.Chunk >= job.ResultSize {
			return v, missing
		}
		v.Data, e = x.loadPart(c.ctx(), tx, id, "out", in.Index)
		return v, e
	})
}

func (c *request) authorizedExchangeResult(db reader) (p.ExchangeJob, exchangeSpec, error) {
	id := c.path("id")
	job, e := scanExchange(db.QueryRowContext(c.ctx(), exchangeSelect+"id=? AND actor=? AND view_key<>'trash' AND job_state IN('completed','partial') AND expires_at>?", id, c.session.User.ID, c.now()))
	if e != nil {
		return job, exchangeSpec{}, e
	}
	spec, e := c.s.exchange().spec(c.ctx(), db, id)
	if e != nil {
		return job, spec, e
	}
	stamp, e := exchangeAccess(c.actor, job.Resource, job.Kind, spec.Plan.Columns)
	if e != nil || stamp != spec.Permission {
		return job, spec, denied
	}
	return job, spec, nil
}

// 只读取已加密存放的错误报告。页面内修正以普通新任务提交，原任务保持不变。
func exchangeIssues(c *request, in p.Page) (p.ExchangeIssues, error) {
	var zero p.ExchangeIssues
	x := c.s.exchange()
	job, spec, e := c.authorizedExchangeResult(x.db)
	if e != nil {
		return zero, e
	}
	if job.Kind != "import" || job.Errors <= 0 || job.ResultSize <= 0 {
		return zero, missing
	}
	if job.ResultSize > exchange.MaxInput {
		return zero, exchangeFailure(exchange.ErrLimit)
	}
	raw := make([]byte, 0, job.ResultSize)
	for i := 0; int64(i)*exchange.Chunk < job.ResultSize; i++ {
		part, e := x.loadPart(c.ctx(), x.db, job.ID, "out", i)
		if e != nil {
			return zero, e
		}
		raw = append(raw, part...)
	}
	if int64(len(raw)) != job.ResultSize || fmt.Sprintf("%x", sha256.Sum256(raw)) != job.ResultDigest {
		return zero, conflict
	}
	out := p.ExchangeIssues{Resource: job.Resource, Duplicate: spec.Duplicate, Items: []p.ExchangeIssue{}}
	for _, col := range spec.Plan.Columns {
		for _, f := range exchange.Fields(job.Resource) {
			if f.Key == col.Key {
				out.Columns = append(out.Columns, p.ExchangeColumn{Key: f.Key, Header: f.Label})
				break
			}
		}
	}
	result, e := exchange.Read(job.Format, raw, func(row exchange.Row) error {
		out.Total++
		if out.Total <= in.Offset || len(out.Items) >= in.Limit {
			return nil
		}
		if len(row.Values) != len(out.Columns)+2 {
			return exchange.ErrFields
		}
		line, e := strconv.Atoi(row.Values[0])
		if e != nil || line < 2 {
			return exchange.ErrFormat
		}
		out.Items = append(out.Items, p.ExchangeIssue{Line: line, Reason: row.Values[1], Values: row.Values[2:]})
		return nil
	})
	if e != nil {
		return zero, exchangeFailure(e)
	}
	if out.Total != job.Errors || len(result.Headers) != len(out.Columns)+2 {
		return zero, conflict
	}
	for i, v := range out.Columns {
		if result.Headers[i+2] != v.Header {
			return zero, conflict
		}
	}
	// 大文件的解析不占用写事务。返回前在审计事务内再核对权限和回收状态。
	return mutate(c, nil, job.ID, func(tx *sql.Tx) (p.ExchangeIssues, error) {
		current, _, e := c.authorizedExchangeResult(tx)
		if e != nil {
			return zero, e
		}
		if current.Revision != job.Revision || current.ResultDigest != job.ResultDigest {
			return zero, conflict
		}
		return out, nil
	})
}
