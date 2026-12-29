package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"math"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestDialectConnectorsAndPaging(t *testing.T) {
	for _, tc := range []struct {
		d                       Dialect
		dsn, param, ident, tail string
	}{
		{SQLite, filepath.Join(t.TempDir(), "a ?b#.db"), "?", `"group"`, " LIMIT ? OFFSET ?"},
		{MySQL, "test@tcp(127.0.0.1:3306)/kit", "?", "\x60group\x60", " LIMIT ? OFFSET ?"},
		{PostgreSQL, "postgres://test@127.0.0.1:5432/kit", "$1", `"group"`, " LIMIT $2 OFFSET $3"},
	} {
		t.Run(string(tc.d), func(t *testing.T) {
			options, err := (Options{Driver: tc.d, DSN: tc.dsn}).normalized()
			if err != nil {
				t.Fatal(err)
			}
			conn, err := options.connector()
			if err != nil {
				t.Fatal(err)
			}
			db := sql.OpenDB(conn)
			defer db.Close()
			// 此处只验证真实驱动构造，不访问 MySQL 和 PostgreSQL。
			d, err := DialectOf(db)
			if err != nil || d != tc.d {
				t.Fatal("驱动选择错误", err)
			}
			field, err := d.Identifier("group")
			if err != nil || field != tc.ident {
				t.Fatal("字段引用错误")
			}
			if _, err = d.Identifier("user.name"); err == nil {
				t.Fatal("只允许单个字段")
			}
			if d.Placeholder(1) != tc.param || d.Placeholder(0) != "" {
				t.Fatal("占位符错误")
			}
			query := "SELECT '?' FROM records WHERE id=" + tc.param + " ORDER BY id"
			args := []any{1}
			got, out, err := d.Paginate(query, args, 3, 20)
			if err != nil || got != query+tc.tail || !reflect.DeepEqual(out, []any{1, 20, int64(40)}) {
				t.Fatal("分页 SQL 或参数错误", got, out, err)
			}
			out[0] = 2
			if args[0] != 1 {
				t.Fatal("改写了原始参数")
			}
		})
	}
	if _, _, err := SQLite.Paginate("SELECT 1", nil, 0, 20); err != ErrPage {
		t.Fatal("页码从 1 开始")
	}
	if int64(math.MaxInt) == math.MaxInt64 {
		if _, _, err := PostgreSQL.Paginate("SELECT 1", nil, math.MaxInt, 3); err != ErrPage {
			t.Fatal("分页偏移溢出")
		}
	}
	if _, err := OpenWithOptions(context.Background(), Options{Driver: "bad", DSN: "test"}); err != ErrOptions {
		t.Fatal("未知驱动不应回退 SQLite")
	}
	for _, dsn := range []string{"postgres://example.invalid/db", "user:synthetic@tcp(localhost)/db", "host=localhost password=synthetic"} {
		if err := (Options{DSN: dsn}).Validate(); err != ErrOptions {
			t.Fatal("连接串不应作为文件路径")
		}
	}
}

func TestMigrationMetadataAndFailedDDLGate(t *testing.T) {
	// SQLite 可执行此处所用两种元数据语法。只核对迁移账本流程，不模拟引擎锁与 DDL 提交语义。
	ctx := context.Background()
	for _, d := range []Dialect{MySQL, PostgreSQL} {
		t.Run(string(d), func(t *testing.T) {
			db, err := Open(ctx, filepath.Join(t.TempDir(), "ledger.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			steps := []Migration{{1, "CREATE TABLE events(n INTEGER)"}, {2, "INSERT INTO events VALUES(1)"}}
			for i := 0; i < 2; i++ {
				if err = d.migrate(ctx, db, "demo", steps); err != nil {
					t.Fatal(err)
				}
			}
			if err = d.migrate(ctx, db, "demo", append(steps, Migration{3, "INVALID SQL"})); err == nil {
				t.Fatal("无效迁移被接受")
			}
			if d == MySQL {
				err = d.migrate(ctx, db, "demo", append(steps, Migration{3, "INSERT INTO events VALUES(2)"}))
				if err == nil || !strings.Contains(err.Error(), "未完成") {
					t.Fatal("未拦截待人工核查的 DDL", err)
				}
			}
			var n int
			if err = db.QueryRowContext(ctx, "SELECT count(*) FROM events").Scan(&n); err != nil || n != 1 {
				t.Fatal("重复执行迁移", err)
			}
		})
	}
}

func TestTransactionAndHistoryGuards(t *testing.T) {
	ctx := context.Background()
	db, err := (Options{DSN: filepath.Join(t.TempDir(), "state.db"), MaxOpenConns: 3}).Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if db.Stats().MaxOpenConnections != 3 {
		t.Fatal("连接池配置无效")
	}
	steps := []Migration{{1, "CREATE TABLE inventory(id INTEGER PRIMARY KEY)"}, {2, "INSERT INTO inventory VALUES(5)"}}
	if err = Migrate(ctx, db, "test", steps...); err != nil {
		t.Fatal(err)
	}
	job, cancel := context.WithCancel(ctx)
	defer cancel()
	err = Transaction(job, db, nil, func(tx *sql.Tx) error {
		if _, e := tx.ExecContext(job, "INSERT INTO inventory VALUES(7)"); e != nil {
			return e
		}
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal("未回滚已取消事务", err)
	}
	stmt, args, err := SQLite.Paginate("SELECT id FROM inventory ORDER BY id", nil, 1, 5)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := db.QueryContext(ctx, stmt, args...)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if !rows.Next() || rows.Scan(&n) != nil || n != 5 || rows.Next() || rows.Err() != nil {
		t.Fatal("已取消写入产生了副作用")
	}
	rows.Close()
	if _, err = db.ExecContext(ctx, "DELETE FROM kit_migrations WHERE version=1"); err != nil {
		t.Fatal(err)
	}
	if err = Migrate(ctx, db, "test", steps...); err == nil {
		t.Fatal("未拦截不连续的历史")
	}
}

type cancelAtFirstRow struct {
	sqliteSession
	cancel context.CancelFunc
	result *emptyRows
}
type emptyRows struct {
	driver.Rows
	closed bool
}

func (r *emptyRows) Close() error { r.closed = true; return nil }

func (s *cancelAtFirstRow) QueryContext(ctx context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
	s.cancel()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return s.result, nil
}

func TestCancelHandoffClosesRows(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fake := &cancelAtFirstRow{cancel: cancel, result: &emptyRows{}}
	rows, err := (&queryConn{fake}).QueryContext(ctx, "SELECT 1", nil)
	if rows != nil || !errors.Is(err, context.Canceled) || !fake.result.closed {
		t.Fatal("交接取消未关闭驱动行集")
	}
}

func TestCanceledReadReleasesWAL(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "wal.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.ExecContext(ctx, "CREATE TABLE state(id INTEGER); INSERT INTO state VALUES(0)"); err != nil {
		t.Fatal(err)
	}
	writer, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	reader, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	for i := 1; i <= 120; i++ {
		read, cancel := context.WithCancel(ctx)
		timer := time.AfterFunc(time.Duration(i%25)*time.Microsecond, cancel)
		var got int
		err = reader.QueryRowContext(read, "SELECT a.id FROM state a LEFT JOIN state b ON b.id=a.id").Scan(&got)
		timer.Stop()
		cancel()
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if _, err = writer.ExecContext(ctx, "UPDATE state SET id=?", i); err != nil {
			t.Fatal(err)
		}
		if err = reader.QueryRowContext(ctx, "SELECT id FROM state").Scan(&got); err != nil || got != i {
			t.Fatalf("旧 WAL 快照 %d，期望 %d，错误 %v", got, i, err)
		}
	}
}
