package storage

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestApplicationParameters(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{`SELECT ?, '?', "?", 'it''s ?', ?||'x'`, `SELECT $1, '?', "?", 'it''s ?', $2||'x'`},
		{`SELECT ? -- ?
         /* ? /* ? */ ? */ , E'a\'b?', ?`, `SELECT $1 -- ?
         /* ? /* ? */ ? */ , E'a\'b?', $2`},
		{`SELECT $tag$?;$tag$, $$'?'$$, ?, ?`, `SELECT $tag$?;$tag$, $$'?'$$, $1, $2`},
		{`SELECT doc ?? ?, doc ?| ARRAY[?], doc ?& ARRAY[?]`, `SELECT doc ? $1, doc ?| ARRAY[$2], doc ?& ARRAY[$3]`},
		{`SELECT $1, $2, '?'`, `SELECT $1, $2, '?'`},
	} {
		if got := PostgreSQL.Bind(tc.in); got != tc.want {
			t.Errorf("Bind(%q) = %q, want %q", tc.in, got, tc.want)
		}
		for _, d := range []Dialect{SQLite, MySQL} {
			if d.Bind(tc.in) != tc.in {
				t.Errorf("%s 不应改变问号", d)
			}
		}
	}
	if DialectFor(nil) != "" || IsUniqueViolation(errors.New("duplicate key")) {
		t.Fatal("不能默认回落到 SQLite 或依赖错误文案")
	}
	for _, dsn := range []string{"user@tcp(localhost)/", "user@tcp(localhost)/example?multiStatements=true"} {
		if _, err := (Options{Driver: MySQL, DSN: dsn}).makeConnector(true); !errors.Is(err, ErrOptions) {
			t.Fatal("应用连接需要独立库且禁止开启多语句")
		}
	}
}

func TestApplicationDatabase(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	driver, dsn := Dialect(os.Getenv("YISURKIT_STORAGE_TEST_DRIVER")), os.Getenv("YISURKIT_STORAGE_TEST_DSN")
	if driver == "" && dsn == "" {
		driver, dsn = SQLite, filepath.Join(t.TempDir(), "application.db")
	} else if (driver != PostgreSQL && driver != MySQL) || dsn == "" {
		t.Fatal("请配置 MySQL 或 PostgreSQL 独立测试库")
	}
	db, err := OpenApplication(ctx, Options{Driver: driver, DSN: dsn, MaxOpenConns: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if DialectFor(db) != driver {
		t.Fatal("未使用所选驱动")
	}
	if driver == MySQL {
		var ready bool
		if err := db.QueryRowContext(ctx, `SELECT @@SESSION.autocommit=1 AND @@SESSION.foreign_key_checks=1
			AND @@SESSION.transaction_isolation='READ-COMMITTED'`).Scan(&ready); err != nil || !ready {
			t.Fatal("应用连接需启用自动提交、外键检查和读已提交", err)
		}
	}
	if driver != SQLite {
		ns := "DATABASE()"
		if driver == PostgreSQL {
			ns = "current_schema()"
		}
		var n int
		if err = db.QueryRowContext(ctx, "SELECT count(*) FROM information_schema.tables WHERE table_schema="+ns).Scan(&n); err != nil || n != 0 {
			t.Fatal("测试库必须为空", err)
		}
	}
	steps := []Migration{{1, `-- 创建表 ; ?
	CREATE TABLE kit_probe (id BIGINT PRIMARY KEY,"key" VARCHAR(64) NOT NULL UNIQUE,enabled SMALLINT NOT NULL CHECK(enabled IN (0,1)));
	/* 跳过 ; */ INSERT INTO kit_probe VALUES (1,'a;''b?',1); -- 末尾注释 ;`}}
	install := func() error {
		return WithSchemaLock(ctx, db, func() error { return Migrate(ctx, db, "probe", steps...) })
	}
	var wg sync.WaitGroup
	for n := 0; n < 3; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := install(); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if t.Failed() {
		return
	}
	canceled, stop := context.WithCancel(ctx)
	stop()
	if err = WithSchemaLock(canceled, db, func() error { t.Fatal("取消后仍进入临界区"); return nil }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if driver != SQLite {
		err = WithSchemaLock(ctx, db, func() error {
			child, done := context.WithTimeout(ctx, 80*time.Millisecond)
			defer done()
			err := WithSchemaLock(child, db, func() error { return errors.New("重复获得锁") })
			if child.Err() == nil || err == nil {
				return errors.New("未能取消等待中的锁")
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if err = install(); err != nil {
			t.Fatal("未能在取消后再次安装", err)
		}
	}
	stmt, err := db.PrepareContext(ctx, `INSERT INTO kit_probe(id,"key",enabled) VALUES(?,?,?)`)
	if err != nil {
		t.Fatal(err)
	}
	defer stmt.Close()
	if _, err = stmt.ExecContext(ctx, int64(2), "值?;'", false); err != nil {
		t.Fatal(err)
	}
	if _, err = stmt.ExecContext(ctx, 2, "duplicate", true); !IsUniqueViolation(err) {
		t.Fatal("应当识别唯一键冲突", err)
	}
	if _, err = stmt.ExecContext(ctx, 3, "invalid", 2); err == nil || IsUniqueViolation(err) {
		t.Fatal("检查约束不属于唯一键冲突", err)
	}
	res, err := db.ExecContext(ctx, "UPDATE kit_probe SET enabled=? WHERE id=?", false, 2)
	if err != nil {
		t.Fatal(err)
	}
	if n, e := res.RowsAffected(); e != nil || n != 1 {
		t.Fatal("未命中记录", n, e)
	}
	err = Write(ctx, db, func(tx *sql.Tx) error {
		items, total, e := PageApplication(ctx, tx, "SELECT count(*) FROM kit_probe WHERE enabled=?", `SELECT "key" FROM kit_probe WHERE enabled=? ORDER BY id`, []any{false}, 2, 0, func(row Scanner) (string, error) { var s string; err := row.Scan(&s); return s, err })
		if e != nil {
			return e
		}
		if total != 1 || len(items) != 1 || items[0] != "值?;'" {
			return errors.New("预编译与分页结果不一致")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = Migrate(ctx, db, "probe", append(steps, Migration{2, `INSERT INTO kit_probe VALUES(4,'ok',1); INVALID SQL`})...); err == nil {
		t.Fatal("非法 SQL 不得通过")
	}
	err = Migrate(ctx, db, "probe", append(steps, Migration{2, `INSERT INTO kit_probe VALUES(4,'retried',1)`})...)
	if driver == MySQL {
		if err == nil || !strings.Contains(err.Error(), "未完成") {
			t.Fatal("不得重放未完成的 MySQL DDL", err)
		}
	} else if err != nil {
		t.Fatal(err)
	}
}
