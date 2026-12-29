package platform

import (
	"context"
	"database/sql"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/cluster"
	"github.com/Awuqing/YiSurKit/server/pkg/codegen"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/openapi"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func (s *Server) document(w http.ResponseWriter, r *http.Request) {
	c := s.newRequest(w, r, Operation{Name: "OpenAPI", Method: "GET", Path: "/v1/docs/openapi.json", Permission: "owner"})
	if err := c.authorize(); err != nil {
		writeProblem(w, c.id, err)
		return
	}
	if err := s.gateway.reload(r.Context(), false); err != nil {
		writeProblem(w, c.id, err)
		return
	}
	rules := *s.gateway.rules.Load()
	doc := openapi.New("YiSurKit", "2.0.0", s.cookieName)
	var ops []openapi.Operation
	definition := s.definition()
	list := s.catalogFor(definition)
	for _, op := range list {
		if op.Input != nil {
			ops = append(ops, openapi.Operation(op))
		}
	}
	if _, _, err := doc.System(ops, reflect.TypeFor[p.Problem](), ""); err != nil {
		writeProblem(w, c.id, err)
		return
	}
	for name, spec := range definition.generated {
		if err := codegen.IncludeContract(doc, spec, func(method, path string) string {
			return generatedOperation(name, method, strings.TrimPrefix(path, "/v1/generated/"+name))
		}); err != nil {
			writeProblem(w, c.id, err)
			return
		}
	}
	if s.cfg.active["apikeys"] {
		doc.SecuritySchemes["apiToken"] = openapi.Object{"type": "http", "scheme": "bearer", "description": "仅适用于显式授权的接口，使用独立访问凭据"}
	}
	if s.bearer != nil {
		doc.SecuritySchemes["bearer"] = openapi.Object{"type": "http", "scheme": "bearer", "bearerFormat": "JWT"}
	}
	for _, op := range list {
		method := strings.ToLower(op.Method)
		path, _ := doc.Paths[op.Path].(openapi.Object)
		if op.Input == nil && path[method] == nil {
			if err := documentNative(doc, op); err != nil {
				writeProblem(w, c.id, err)
				return
			}
		}
		target := doc.Paths[op.Path].(openapi.Object)[method].(openapi.Object)
		if target["summary"] == nil {
			target["summary"] = op.Summary
		}
		rule := rules[op.Name]
		group := groups(op)
		if rule.Group != "" {
			group = rule.Group
		}
		target["tags"] = []string{group}
		if rule.Title != "" {
			target["summary"] = rule.Title
		}
		if rule.Disabled {
			target["x-disabled"] = true
		}
		if rule.Needed != "" {
			target["x-additional-permission"] = rule.Needed
		}
		if rule.PerMinute > 0 {
			target["x-per-minute"] = rule.PerMinute
		}
		if rule.Deprecated {
			target["deprecated"] = true
			target["x-deprecated-at"] = rule.DeprecatedAt
			if rule.Successor != "" {
				target["x-replaced-by"] = rule.Successor
			}
		}
		if op.Permission != "public" && (s.bearer != nil || s.cfg.active["apikeys"] && programmatic(op)) {
			required := openapi.Object{"session": []string{}}
			if op.Method != "GET" {
				required["csrf"] = []string{}
			}
			options := []openapi.Object{required}
			if s.bearer != nil {
				options = append(options, openapi.Object{"bearer": []string{}})
			}
			if s.cfg.active["apikeys"] && programmatic(op) {
				options = append(options, openapi.Object{"apiToken": []string{}})
			}
			target["security"] = options
		}
	}
	data, err := doc.Encode()
	if err != nil {
		writeProblem(w, c.id, err)
		return
	}
	_, _ = w.Write(data)
}

func (g *gateway) record(w *statusWriter, r *http.Request, start time.Time) {
	c := w.current
	if c == nil || c.op.Name == "" || r.Context().Err() != nil {
		return
	}
	now := g.s.now()
	took := time.Since(start)
	g.traffic.Record(c.op.Name, now, w.status, w.size, took)
	// 路由模板不包含查询、令牌、原始 URL 或请求体。
	trace := cluster.Headers(r.Context()).Get("Traceparent")
	if len(trace) == 55 {
		trace = trace[3:35]
	} else {
		trace = ""
	}
	v := p.AccessLog{Received: w.received, Application: c.application, Credential: c.credential, ID: identity.ID(), RequestID: c.id, TraceID: trace, Action: c.op.Name, Method: r.Method, Path: c.op.Path, Actor: c.login.UserID, Source: c.ip, Status: w.status, Elapsed: took.Milliseconds(), Bytes: w.size, CreatedAt: now, Error: w.problem}
	select {
	case g.pending <- g.enqueueEntry(c, v):
	default:
		g.dropped.Add(1)
	}
	if len(g.pending) == 256 {
		g.s.Wake()
	}
}
func (g *gateway) flush(ctx context.Context, limit int) {
	if len(g.pending) == 0 {
		return
	}
	g.writer.Lock()
	defer g.writer.Unlock()
	for remain := min(limit, len(g.pending)); remain > 0; {
		n := min(64, remain)
		vals := make([]any, 0, n*17)
		var batch []auditEntry
		x := g.s.auditor()
		if x != nil {
			batch = make([]auditEntry, 0, n)
		}
		for range n {
			v := <-g.pending
			if x != nil && v.extra != nil {
				v.extra.SourceTag = x.accessTag(v.AccessLog)
				batch = append(batch, *v.extra)
			}
			vals = append(vals, v.ID, v.RequestID, v.TraceID, v.Action, v.Method, v.Path, v.Actor, v.Source, v.Status, v.Elapsed, v.Bytes, v.CreatedAt, v.Error, v.Resolution, v.Received, v.Application, v.Credential)
		}
		const row = "(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)"
		if err := g.insertBatch(ctx, "INSERT INTO kit_access_log(id,request_id,trace_id,operation,method,pattern,actor_id,source_addr,status_code,elapsed_ms,bytes_sent,created_at,error_code,resolution,bytes_received,application_id,credential_id) VALUES "+row+strings.Repeat(","+row, n-1), vals, batch); err != nil {
			g.dropped.Add(int64(n))
			return
		}
		remain -= n
	}
}
func accessLogs(c *request, in p.AccessLogQuery) (out p.AccessLogs, err error) {
	c.s.gateway.flush(c.ctx(), 4096)
	q := "SELECT id,request_id,trace_id,operation,method,pattern,actor_id,source_addr,status_code,elapsed_ms,bytes_sent,created_at,error_code,resolution,bytes_received,application_id,credential_id FROM kit_access_log WHERE 1=1"
	var args []any
	for _, v := range []struct{ col, word string }{{"request_id", in.RequestID}, {"trace_id", in.TraceID}, {"operation", in.Operation}, {"actor_id", in.Actor}} {
		if v.word != "" {
			q += " AND " + v.col + "=?"
			args = append(args, v.word)
		}
	}
	switch in.Category {
	case "error":
		q += " AND status_code>=500"
	case "security":
		q += " AND status_code IN (401,403,429)"
	case "slow":
		q += " AND elapsed_ms>=500"
	case "open":
		q += " AND status_code>=400 AND resolution=''"
	case "":
	default:
		return out, bad("category")
	}
	if in.From > 0 {
		q += " AND created_at>=?"
		args = append(args, in.From)
	}
	if in.Until > 0 {
		q += " AND created_at<?"
		args = append(args, in.Until)
	}
	out.Items, out.Total, err = page(c, in.Page, q+" ORDER BY created_at DESC,id DESC", args, func(r scanner) (v p.AccessLog, e error) {
		e = r.Scan(&v.ID, &v.RequestID, &v.TraceID, &v.Action, &v.Method, &v.Path, &v.Actor, &v.Source, &v.Status, &v.Elapsed, &v.Bytes, &v.CreatedAt, &v.Error, &v.Resolution, &v.Received, &v.Application, &v.Credential)
		return
	})
	return
}
func resolveError(c *request, in p.ResolveError) (p.Empty, error) {
	if !textOK(in.Note, 240) {
		return p.Empty{}, bad("note")
	}
	id := c.path("id")
	return mutate(c, in, id, func(tx *sql.Tx) (p.Empty, error) {
		return p.Empty{}, identity.Updated(tx.ExecContext(c.ctx(), "UPDATE kit_access_log SET resolution=? WHERE id=? AND status_code>=400 AND resolution=''", in.Note, id))
	})
}
