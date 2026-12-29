package platform

import (
	"context"
	"database/sql"
	"io"
	"net/netip"
	"slices"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const gatewayLimitSchema = `ALTER TABLE kit_access_log ADD COLUMN bytes_received BIGINT NOT NULL DEFAULT 0;
ALTER TABLE kit_access_log ADD COLUMN application_id VARCHAR(128) NOT NULL DEFAULT '';
ALTER TABLE kit_access_log ADD COLUMN credential_id VARCHAR(128) NOT NULL DEFAULT '';
CREATE INDEX kit_access_client ON kit_access_log(application_id,created_at);
CREATE INDEX kit_access_token ON kit_access_log(credential_id,created_at);
CREATE INDEX kit_access_user ON kit_access_log(actor_id,created_at);
CREATE TABLE kit_call_limits(
 id VARCHAR(64) PRIMARY KEY,scope_kind VARCHAR(32) NOT NULL,subject_id VARCHAR(128) NOT NULL,
 operation VARCHAR(128) NOT NULL,display_name VARCHAR(128) NOT NULL,per_minute BIGINT NOT NULL,per_day BIGINT NOT NULL,
 minute_slot BIGINT NOT NULL DEFAULT 0,minute_used BIGINT NOT NULL DEFAULT 0,
 day_slot BIGINT NOT NULL DEFAULT 0,day_used BIGINT NOT NULL DEFAULT 0,revision BIGINT NOT NULL,
 UNIQUE(scope_kind,subject_id,operation)
);`

type trafficBody struct {
	io.ReadCloser
	rec *statusWriter
}

func (b *trafficBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.rec.received += int64(n)
	return n, err
}

type callMatch struct{ scope, target, operation string }
type callIndex map[callMatch]string
type quotaWriter interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func (g *gateway) loadLimits(ctx context.Context) (callIndex, error) {
	rows, err := g.s.db.QueryContext(ctx, "SELECT id,scope_kind,subject_id,operation FROM kit_call_limits")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	index := callIndex{}
	for rows.Next() {
		var m callMatch
		var id string
		if err = rows.Scan(&id, &m.scope, &m.target, &m.operation); err != nil {
			return nil, err
		}
		index[m] = id
	}
	return index, rows.Err()
}
func limitable(op Operation) bool { return !protected(op) || programmatic(op) }
func limitApplies(scope string, op Operation) bool {
	if scope == "application" {
		return op.Name == "OAuthUserInfo" || op.Name == "OAuthExchange"
	}
	if scope == "credential" {
		return programmatic(op)
	}
	return limitable(op)
}
func (c *request) matches() []string {
	g := c.s.gateway
	if g == nil {
		return nil
	}
	index := *g.limits.Load()
	if len(index) == 0 {
		return nil
	}
	var ids []string
	add := func(scope, target string) {
		if id := index[callMatch{scope, target, ""}]; id != "" {
			ids = append(ids, id)
		}
		if id := index[callMatch{scope, target, c.op.Name}]; id != "" {
			ids = append(ids, id)
		}
	}
	if c.application != "" {
		add("application", c.application)
	} else if limitable(c.op) {
		add("global", "")
		add("ip", c.ip)
		if c.login.UserID != "" {
			add("user", c.login.UserID)
		}
		if c.credential != "" {
			add("credential", c.credential)
		}
	}
	// 固定加锁顺序。某一条额度不足时，整个请求的持久计数一起回滚。
	slices.Sort(ids)
	return ids
}
func (c *request) prepareAppLimits() error {
	if g := c.s.gateway; g != nil {
		return g.reload(c.ctx(), false)
	}
	return nil
}
func (c *request) chargeApplication(tx *sql.Tx, app, uid string) error {
	c.application = app
	c.login.UserID = uid
	ids := c.matches()
	if len(ids) == 0 {
		return nil
	}
	if tx != nil {
		return c.debit(tx, ids)
	}
	return storage.Write(c.ctx(), c.s.db, func(tx *sql.Tx) error { return c.debit(tx, ids) })
}
func (c *request) chargeLimits() error {
	if c.credential != "" {
		if err := c.limit("access:"+c.credential, c.credentialRPM, 60); err != nil {
			return err
		}
	}
	ids := c.matches()
	if len(ids) == 0 {
		if c.credential != "" {
			return c.chargeCredential(c.s.db)
		}
		return nil
	}
	return storage.Write(c.ctx(), c.s.db, func(tx *sql.Tx) error {
		if err := c.debit(tx, ids); err != nil {
			return err
		}
		if c.credential != "" {
			return c.chargeCredential(tx)
		}
		return nil
	})
}
func (c *request) debit(tx *sql.Tx, ids []string) error {
	now := c.now()
	minute, day := now/60, now/86400
	for _, id := range ids {
		r, err := tx.ExecContext(c.ctx(), `UPDATE kit_call_limits SET
 minute_used=CASE WHEN minute_slot=? THEN minute_used+1 ELSE 1 END,minute_slot=?,
 day_used=CASE WHEN day_slot=? THEN day_used+1 ELSE 1 END,day_slot=?
 WHERE id=? AND (per_minute=0 OR minute_slot<>? OR minute_used<per_minute) AND (per_day=0 OR day_slot<>? OR day_used<per_day)`, minute, minute, day, day, id, minute, day)
		if err != nil {
			return err
		}
		n, err := r.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return limited
		}
	}
	return nil
}
func listCallLimits(c *request, in p.Page) (out p.CallLimits, err error) {
	out.Scopes = []string{"global", "ip", "user"}
	if c.s.cfg.active["apikeys"] {
		out.Scopes = append(out.Scopes, "credential")
	}
	if c.s.cfg.active["federation"] {
		out.Scopes = append(out.Scopes, "application")
	}
	now := c.now()
	out.Items, out.Total, err = page(c, in, `SELECT id,scope_kind,subject_id,operation,display_name,per_minute,per_day,revision,
 CASE WHEN minute_slot=? THEN minute_used ELSE 0 END,CASE WHEN day_slot=? THEN day_used ELSE 0 END
 FROM kit_call_limits ORDER BY scope_kind,display_name,id`, []any{now / 60, now / 86400}, func(row scanner) (v p.CallLimit, e error) {
		e = row.Scan(&v.ID, &v.Scope, &v.Target, &v.Operation, &v.Name, &v.PerMinute, &v.PerDay, &v.Revision, &v.MinuteUsed, &v.DayUsed)
		return
	})
	return
}
func (c *request) callers(scope string) string {
	switch scope {
	case "credential":
		if c.s.cfg.active["apikeys"] {
			return "SELECT id,label FROM kit_credentials WHERE revoked=0"
		}
	case "application":
		if c.s.cfg.active["federation"] {
			return "SELECT id,name FROM kit_fed_apps WHERE enabled=1"
		}
	case "user":
		return "SELECT id,name FROM kit_accounts WHERE disabled=0"
	}
	return ""
}
func callTargets(c *request, in p.CallTargetQuery) (out p.CallTargets, err error) {
	q := c.callers(in.Scope)
	if q == "" || in.Scope == "user" {
		return out, bad("scope")
	}
	var args []any
	col := "name"
	if in.Scope == "credential" {
		q += " AND expires_at>?"
		args = append(args, c.now())
		col = "label"
	}
	if in.Keyword != "" {
		q += " AND (replace(" + col + ",?,'')<>" + col + " OR id=?)"
		args = append(args, in.Keyword, in.Keyword)
	}
	out.Items, err = storage.List(c.ctx(), c.s.db, q+" ORDER BY "+col+",id LIMIT 60", args, func(r scanner) (v p.CallTarget, e error) { e = r.Scan(&v.ID, &v.Name); return })
	return
}
func (c *request) targetLabel(tx *sql.Tx, in p.CallLimitInput) (string, error) {
	if in.Scope == "global" && in.Target == "" {
		return "", nil
	}
	if in.Scope == "ip" {
		ip, err := netip.ParseAddr(in.Target)
		if err != nil || ip.Zone() != "" || ip.String() != in.Target {
			return "", bad("ip")
		}
		return in.Target, nil
	}
	q := c.callers(in.Scope)
	if q == "" || !textOK(in.Target, 128) {
		return "", bad("scope")
	}
	var id, name string
	err := tx.QueryRowContext(c.ctx(), q+" AND id=?", in.Target).Scan(&id, &name)
	if err == sql.ErrNoRows || err == nil && id != in.Target {
		return "", bad("target")
	}
	return name, err
}
func setCallLimit(c *request, in p.CallLimitInput) (p.CallLimitInput, error) {
	in.Target = strings.TrimSpace(in.Target)
	if in.PerMinute < 0 || in.PerDay < 0 || in.PerMinute > 100000000 || in.PerDay > 10000000000 || in.PerMinute+in.PerDay == 0 || in.Revision < 0 || (in.Revision == 0) != (in.ID == "") {
		return in, bad("limits")
	}
	if in.Operation != "" && !slices.ContainsFunc(c.s.catalog(), func(op Operation) bool { return op.Name == in.Operation && limitApplies(in.Scope, op) }) {
		return in, bad("operation")
	}
	if in.ID == "" {
		in.ID = identity.ID()
	}
	out, err := mutate(c, in, in.ID, func(tx *sql.Tx) (p.CallLimitInput, error) {
		label, e := c.targetLabel(tx, in)
		if e != nil {
			return in, e
		}
		if in.Revision == 0 {
			e = revisionUpdated(tx.ExecContext(c.ctx(), `INSERT INTO kit_call_limits(id,scope_kind,subject_id,operation,display_name,per_minute,per_day,revision) VALUES(?,?,?,?,?,?,?,1)`, in.ID, in.Scope, in.Target, in.Operation, label, in.PerMinute, in.PerDay))
		} else {
			e = revisionUpdated(tx.ExecContext(c.ctx(), `UPDATE kit_call_limits SET display_name=?,per_minute=?,per_day=?,revision=revision+1 WHERE id=? AND revision=? AND scope_kind=? AND subject_id=? AND operation=?`, label, in.PerMinute, in.PerDay, in.ID, in.Revision, in.Scope, in.Target, in.Operation))
		}
		in.Revision++
		return in, e
	})
	if err == nil {
		err = c.s.gateway.reload(c.ctx(), true)
	}
	return out, err
}
func removeCallLimit(c *request, in p.Revision) (p.Empty, error) {
	id := c.path("id")
	out, err := mutate(c, in, id, func(tx *sql.Tx) (p.Empty, error) {
		return p.Empty{}, revisionUpdated(tx.ExecContext(c.ctx(), "DELETE FROM kit_call_limits WHERE id=? AND revision=?", id, in.Revision))
	})
	if err == nil {
		err = c.s.gateway.reload(c.ctx(), true)
	}
	return out, err
}
func accessUsage(c *request, in p.UsageQuery) (out p.AccessUsage, err error) {
	g := c.s.gateway
	g.flush(c.ctx(), 4096)
	out.Dropped = g.dropped.Load()
	out.Until = c.now()
	out.From = out.Until - int64(max(1, in.Days))*86400
	q := `SELECT operation,COUNT(*),SUM(CASE WHEN status_code<400 THEN 1 ELSE 0 END),SUM(CASE WHEN status_code=429 THEN 1 ELSE 0 END),SUM(elapsed_ms),SUM(bytes_received),SUM(bytes_sent),MAX(created_at) FROM kit_access_log WHERE created_at>? AND created_at<=?`
	args := []any{out.From, out.Until}
	if in.Scope != "" && in.Scope != "global" {
		col := map[string]string{"ip": "source_addr", "user": "actor_id", "application": "application_id", "credential": "credential_id"}[in.Scope]
		if col == "" || !textOK(in.Target, 128) {
			return out, bad("target")
		}
		q += " AND " + col + "=?"
		args = append(args, in.Target)
	} else if in.Target != "" {
		return out, bad("target")
	}
	if in.Operation != "" {
		q += " AND operation=?"
		args = append(args, in.Operation)
	}
	out.Items, err = storage.List(c.ctx(), c.s.db, q+" GROUP BY operation ORDER BY COUNT(*) DESC,operation", args, func(r scanner) (v p.RouteUsage, e error) {
		e = r.Scan(&v.Operation, &v.Requests, &v.Success, &v.Rejected, &v.Elapsed, &v.Received, &v.Sent, &v.Last)
		return
	})
	return
}
