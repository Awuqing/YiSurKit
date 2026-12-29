package platform

import (
	"database/sql"
	"github.com/Awuqing/YiSurKit/server/pkg/codegen"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/monitor"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
	"runtime"
)

func handleMonitor(c *request, _ p.Empty) (p.Monitor, error) {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return p.Monitor{StartedAt: c.s.started, Now: c.now(), Goroutines: runtime.NumGoroutine(), HeapBytes: m.HeapAlloc, API: c.s.metrics.Snapshot(c.now()), Database: monitor.Database(c.ctx(), c.s.db), Storage: c.s.cfg.FileDriver, Cache: c.s.cfg.Cache.Stats(c.ctx())}, nil
}
func handleLogins(c *request, in p.LoginQuery) (out p.LoginEvents, err error) {
	if in.CreatedTo != 0 && in.CreatedFrom >= in.CreatedTo {
		return out, bad("createdFrom/createdTo")
	}
	q := "SELECT id,user_id,method,client,result,request_id,created FROM kit_login_log WHERE 1=1"
	var args []any
	if in.UserID != "" {
		q += " AND user_id=?"
		args = append(args, in.UserID)
	}
	if in.RequestID != "" {
		q += " AND request_id=?"
		args = append(args, in.RequestID)
	}
	if in.CreatedFrom != 0 {
		q += " AND created>=?"
		args = append(args, in.CreatedFrom)
	}
	if in.CreatedTo != 0 {
		q += " AND created<?"
		args = append(args, in.CreatedTo)
	}
	out.Items, out.Total, err = page(c, in.Page, q+" ORDER BY created DESC,rowid DESC", args, func(s scanner) (v p.LoginEvent, err error) {
		err = s.Scan(&v.ID, &v.UserID, &v.Method, &v.Client, &v.Result, &v.RequestID, &v.CreatedAt)
		return
	})
	return
}
func handleDeleteConfig(c *request, in p.Revision) (p.Empty, error) {
	return mutate(c, in, c.path("kind")+"/"+c.path("key"), func(tx *sql.Tx) (p.Empty, error) {
		return p.Empty{}, identity.Updated(tx.ExecContext(c.ctx(), `DELETE FROM kit_config WHERE kind=? AND "key"=? AND revision=?`, c.path("kind"), c.path("key"), in.Revision))
	})
}
func handleTemplates(c *request, _ p.Empty) (p.Templates, error) {
	if len(c.s.cfg.InspectTables) == 0 {
		return p.Templates{Items: []p.Spec{}}, nil
	}
	items, err := codegen.Inspect(c.ctx(), c.s.db, c.s.cfg.InspectTables)
	return p.Templates{Items: items}, err
}
func handlePreview(c *request, in p.Spec) (p.Result, error) {
	if err := c.allowBinding(in); err != nil {
		return p.Result{}, err
	}
	return codegen.Preview(in)
}
func handleArchive(c *request, in p.Spec) (p.Archive, error) {
	if err := c.allowBinding(in); err != nil {
		return p.Archive{}, err
	}
	data, err := codegen.Archive(in)
	if err != nil {
		return p.Archive{}, err
	}
	err = storage.Write(c.ctx(), c.s.db, func(tx *sql.Tx) error {
		if e := c.authenticate(tx); e != nil {
			return e
		}
		return c.audit(tx, c.login.UserID, in.Name)
	})
	if err != nil {
		return p.Archive{}, err
	}
	return p.Archive{Filename: codegen.Filename(in), Data: data}, nil
}
