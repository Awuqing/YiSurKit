package codegen

import (
	"context"
	"database/sql"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// Recycle 在生成器自建表的删除事务中保存回收索引。宿主未设置时保持原来的删除行为。
type Recycle func(tx *sql.Tx, id, revision int64) error
type recycleKey struct{}

func WithRecycle(ctx context.Context, fn Recycle) context.Context {
	return context.WithValue(ctx, recycleKey{}, fn)
}

// Recover 只接受生成器的逻辑模块名。0 是自建表的回收状态，原表永不进入此流程。
func Recover(ctx context.Context, tx *sql.Tx, d storage.Dialect, module string, id, revision int64, purge bool) error {
	if id < 1 || revision < 1 || revision >= maxNumber {
		return badInput
	}
	table, err := d.Identifier("gen_" + module)
	if err != nil {
		return err
	}
	var res sql.Result
	if purge {
		res, err = tx.ExecContext(ctx, d.Bind("DELETE FROM "+table+" WHERE id=? AND revision=0"), id)
	} else {
		res, err = tx.ExecContext(ctx, d.Bind("UPDATE "+table+" SET revision=?,updated_at=? WHERE id=? AND revision=0"), revision+1, time.Now().Unix(), id)
	}
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return sql.ErrNoRows
	}
	return err
}
