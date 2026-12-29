package platform

import (
	"strconv"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func auditWhere(in p.AuditFilter) (string, []any, error) {
	if in.From < 0 || in.Until < 0 || in.Until != 0 && in.Until <= in.From {
		return "", nil, bad("dates")
	}
	q := auditStreamSQL + " WHERE 1=1"
	var args []any
	if in.From > 0 {
		q += " AND created_at>=?"
		args = append(args, in.From)
	}
	if in.Until > 0 {
		q += " AND created_at<?"
		args = append(args, in.Until)
	}
	for _, f := range []struct{ col, value string }{
		{"operation", in.Action}, {"subject_key", in.Actor}, {"request_key", in.Request}, {"kind", in.Kind}, {"result", in.Result},
	} {
		if f.value != "" {
			if !auditCode.MatchString(f.value) {
				return "", nil, bad("filter")
			}
			q += " AND " + f.col + "=?"
			args = append(args, f.value)
		}
	}
	return q, args, nil
}
func auditEvents(c *request, in p.AuditEventQuery) (v p.AuditEvents, err error) {
	q, args, err := auditWhere(in.AuditFilter)
	if err != nil {
		return v, err
	}
	x := c.s.auditor()
	x.gateway.flush(c.ctx(), 4096)
	v.Items, v.Total, err = page(c, in.Page, q+" ORDER BY seq DESC", args, func(row scanner) (p.AuditEvent, error) {
		a, e := x.scan(row)
		return a.Event, e
	})
	return
}
func exportAudit(c *request, in p.AuditFilter) (p.AuditDownload, error) {
	if in.From == 0 || in.Until == 0 || in.Until-in.From > 32*86400 {
		return p.AuditDownload{}, bad("dates")
	}
	q, args, err := auditWhere(in)
	if err != nil {
		return p.AuditDownload{}, err
	}
	x := c.s.auditor()
	x.gateway.flush(c.ctx(), 4096)
	rows, err := storage.List(c.ctx(), x.db, q+" ORDER BY seq LIMIT 1001", args, x.scan)
	if err != nil {
		return p.AuditDownload{}, err
	}
	if len(rows) > 1000 {
		return p.AuditDownload{}, fail(409, "audit_export_large", "单次最多导出 1000 条，请缩小日期或增加筛选条件")
	}
	if err = x.checkSources(c.ctx(), x.db, rows); err != nil {
		return p.AuditDownload{}, err
	}
	content, err := auditLines(rows)
	if err != nil {
		return p.AuditDownload{}, err
	}
	return p.AuditDownload{Name: "audit-export-" + strconv.FormatInt(in.From, 10) + ".jsonl", Digest: auditDigest(content), Content: content}, nil
}
