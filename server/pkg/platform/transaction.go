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
	return c.auditWithChanges(tx, actor, target, nil)
}
func (c *request) auditWithChanges(tx *sql.Tx, actor, target string, before auditFields) error {
	id, now := identity.ID(), c.now()
	if err := identity.AuditWithID(c.ctx(), tx, id, actor, c.op.Name, target, c.id, now); err != nil {
		return err
	}
	if err := c.protectOperation(tx, id, actor, target, now, before); err != nil {
		return err
	}
	if !c.s.embedded && changesPolicy(c.op.Name) {
		if e := identity.Updated(tx.ExecContext(c.ctx(), "UPDATE kit_policy_revision SET revision=revision+1 WHERE id=1")); e != nil {
			return e
		}
	}
	return c.emit(tx, c.op.Name, target)
}

// emit 只接收事件名和业务引用，不把操作内容写入事件。
func (c *request) emit(tx *sql.Tx, name, resource string) error {
	if c.s.publisher == nil {
		return nil
	}
	return c.s.publisher(c, tx, name, resource)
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
	err = storage.Within(c.ctx(), c.s.db, func(txCtx context.Context, tx *sql.Tx) error {
		original := c.r
		c.r = original.WithContext(txCtx)
		defer func() { c.r = original }()
		if e := c.s.lockSystem(c.ctx(), tx); e != nil {
			return e
		}
		if e := c.authenticate(tx); e != nil {
			return e
		}
		before, e := c.auditBefore(tx, target)
		if e != nil {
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
		return c.auditWithChanges(tx, c.session.User.ID, target, before)
	})
	return
}
func page[T any](c *request, in p.Page, q string, args []any, scan func(scanner) (T, error)) ([]T, int, error) {
	return storage.PageApplication(c.ctx(), c.s.db, "SELECT COUNT(*) FROM ("+q+") AS page_rows", q, args, in.Limit, in.Offset, scan)
}
