package platform

import (
	"context"
	"database/sql"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

type reader = storage.Reader
type scanner = storage.Scanner

func (c *request) audit(tx *sql.Tx, actor, target string) error {
	return identity.Audit(c.ctx(), tx, actor, c.op.Name, target, c.id, c.now())
}

func revisionUpdated(result sql.Result, err error) error {
	if storage.IsUniqueViolation(err) {
		return identity.ErrRevision
	}
	return identity.Updated(result, err)
}

// 目录、角色、部门等写入依赖多行状态，先串行化这些检查，避免并发移动产生环。
func (s *Server) lockSystem(ctx context.Context, tx *sql.Tx) error {
	if storage.DialectFor(s.db) == storage.SQLite {
		return nil
	}
	var mode string
	return tx.QueryRowContext(ctx, "SELECT mode FROM kit_environment FOR UPDATE").Scan(&mode)
}

// 写入时重新校验角色和会话。幂等资源的回执仅保存 ID。
func mutate[T any](c *request, input any, target string, fn func(*sql.Tx) (T, error)) (out T, err error) {
	err = storage.Write(c.ctx(), c.s.db, func(tx *sql.Tx) error {
		if e := c.s.lockSystem(c.ctx(), tx); e != nil {
			return e
		}
		if e := c.authenticate(tx); e != nil {
			return e
		}
		v, e := fn(tx)
		if e != nil {
			return e
		}
		out = v
		if u, ok := any(v).(p.User); ok {
			target = u.ID
		}
		return c.audit(tx, c.session.User.ID, target)
	})
	return
}
func page[T any](c *request, in p.Page, q string, args []any, scan func(scanner) (T, error)) ([]T, int, error) {
	return storage.PageApplication(c.ctx(), c.s.db, "SELECT COUNT(*) FROM ("+q+") AS page_rows", q, args, in.Limit, in.Offset, scan)
}
