package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

type Migration struct {
	Version int
	SQL     string
}

type executor interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func (d Dialect) metadataSQL() string {
	switch d {
	case MySQL:
		return `CREATE TABLE IF NOT EXISTS kit_migrations(module VARBINARY(191) NOT NULL, version INTEGER NOT NULL, digest VARBINARY(32) NOT NULL, applied_at BIGINT NOT NULL, PRIMARY KEY(module,version))`
	case PostgreSQL:
		return `CREATE TABLE IF NOT EXISTS kit_migrations(module TEXT NOT NULL, version INTEGER NOT NULL, digest BYTEA NOT NULL, applied_at BIGINT NOT NULL, PRIMARY KEY(module,version))`
	default:
		return `CREATE TABLE IF NOT EXISTS kit_migrations(module TEXT NOT NULL, version INTEGER NOT NULL, digest BLOB NOT NULL, applied_at INTEGER NOT NULL DEFAULT(unixepoch()), PRIMARY KEY(module,version))`
	}
}

// Migrate 校验连续版本、历史摘要和降级，SQL 内容由调用者按目标数据库提供。
// SQLite、PostgreSQL 使用事务。MySQL DDL 可能隐式提交，保留未完成标记以阻止自动重放。
func Migrate(ctx context.Context, db *sql.DB, module string, steps ...Migration) error {
	d, err := DialectOf(db)
	if err != nil {
		return err
	}
	if strings.TrimSpace(module) == "" || len(steps) == 0 || d == MySQL && len(module) > 191 {
		return errors.New("迁移清单无效")
	}
	for n, v := range steps {
		if v.Version != n+1 || strings.TrimSpace(v.SQL) == "" {
			return fmt.Errorf("%s: 迁移版本不连续或 SQL 为空", module)
		}
	}
	if d == MySQL {
		conn, err := db.Conn(ctx)
		if err != nil {
			return err
		}
		defer conn.Close()
		return d.migrate(ctx, conn, module, steps)
	}
	return Write(ctx, db, func(tx *sql.Tx) error {
		if d == PostgreSQL {
			// 锁的生命周期由事务管理，避免并发首次建表。
			if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(1846137952)`); err != nil {
				return err
			}
		}
		return d.migrate(ctx, tx, module, steps)
	})
}

func (d Dialect) history(ctx context.Context, db executor, module string, steps []Migration) (int, error) {
	rows, err := db.QueryContext(ctx, "SELECT version,digest FROM kit_migrations WHERE module="+d.Placeholder(1)+" ORDER BY version", module)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var done int
	for rows.Next() {
		var version int
		var digest []byte
		if err = rows.Scan(&version, &digest); err != nil {
			return 0, err
		}
		if version != done+1 {
			return 0, fmt.Errorf("%s: 已应用迁移不连续", module)
		}
		if version > len(steps) {
			return 0, fmt.Errorf("%s: 数据版本 %d 高于当前程序", module, version)
		}
		if len(digest) == 0 {
			return 0, fmt.Errorf("%s: 迁移 %d 未完成，请先核对数据库", module, version)
		}
		want := sha256.Sum256([]byte(steps[done].SQL))
		if !bytes.Equal(digest, want[:]) {
			return 0, fmt.Errorf("%s: 已应用迁移 %d 被修改", module, version)
		}
		done++
	}
	return done, rows.Err()
}

func (d Dialect) migrate(ctx context.Context, db executor, module string, steps []Migration) error {
	if _, err := db.ExecContext(ctx, d.metadataSQL()); err != nil {
		return err
	}
	done, err := d.history(ctx, db, module, steps)
	if err != nil {
		return err
	}
	add := "INSERT INTO kit_migrations(module,version,digest,applied_at) VALUES(" + d.Placeholder(1) + "," + d.Placeholder(2) + "," + d.Placeholder(3) + "," + d.Placeholder(4) + ")"
	for _, v := range steps[done:] {
		if d == MySQL {
			// 先写空摘要占位。主键竞争失败的进程不能执行同一份 DDL。
			if _, err = db.ExecContext(ctx, add, module, v.Version, []byte{}, int64(0)); err != nil {
				return err
			}
		}
		if _, err = db.ExecContext(ctx, v.SQL); err != nil {
			return fmt.Errorf("%s: 迁移 %d: %w", module, v.Version, err)
		}
		hash := sha256.Sum256([]byte(v.SQL))
		if d == MySQL {
			res, e := db.ExecContext(ctx, "UPDATE kit_migrations SET digest=?,applied_at=? WHERE module=? AND version=? AND LENGTH(digest)=0", hash[:], time.Now().Unix(), module, v.Version)
			if e != nil {
				return e
			}
			if count, e := res.RowsAffected(); e != nil || count != 1 {
				return errors.New("迁移状态写入失败")
			}
		} else if _, err = db.ExecContext(ctx, add, module, v.Version, hash[:], time.Now().Unix()); err != nil {
			return err
		}
	}
	return nil
}
