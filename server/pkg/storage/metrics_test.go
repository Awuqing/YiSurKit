package storage

import (
	"context"
	"database/sql/driver"
	"path/filepath"
	"testing"
	"time"
)

func TestObservedApplication(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	opts := Options{Driver: SQLite, DSN: filepath.Join(dir, "observed.db")}
	db, err := OpenObservedApplication(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if DialectFor(db) != SQLite {
		t.Fatal("方言不一致")
	}
	if _, err = db.ExecContext(ctx, "CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, "INSERT INTO items VALUES(?,?)", 2, "test"); err != nil {
		t.Fatal(err)
	}
	stmt, err := db.PrepareContext(ctx, "SELECT name FROM items WHERE id=?")
	if err != nil {
		t.Fatal(err)
	}
	defer stmt.Close()
	var out string
	if err = stmt.QueryRowContext(ctx, 2).Scan(&out); err != nil || out != "test" {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, "INSERT INTO items VALUES(?,?)", 2, "again"); !IsUniqueViolation(err) {
		t.Fatal("唯一冲突丢失", err)
	}
	m, ok := QueryStats(db)
	if !ok || m.Total != 4 || m.Failed != 1 || m.Elapsed <= 0 || m.Longest > m.Elapsed {
		t.Fatal("统计错误", m)
	}
	d := db.Driver().(*applicationDriver).connector.metrics
	d.record(WithQuerySource(ctx, "OrderList"), time.Now().Add(-time.Second), driver.ErrSkip)
	d.record(WithQuerySource(ctx, "OrderList"), time.Now().Add(-time.Second), driver.ErrBadConn)
	m, _ = QueryStats(db)
	if m.Total != 5 || m.Slow != 1 || m.ConnectionErrors != 1 {
		t.Fatal("降级查询重复计数或断连未记录", m)
	}
	if calls := SlowQueries(db); len(calls) != 1 || calls[0].Source != "OrderList" || !calls[0].Failed {
		t.Fatal("慢查询来源不正确", calls)
	}
	for i := 0; i < 103; i++ {
		d.record(WithQuerySource(ctx, "/private/?value"), time.Now().Add(-time.Second), nil)
	}
	if calls := SlowQueries(db); len(calls) != 100 || calls[0].Source != "" {
		t.Fatal("不应保留原始地址或超过容量")
	}
	regular, err := OpenApplication(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer regular.Close()
	if _, ok = QueryStats(regular); ok {
		t.Fatal("未开启监控的连接被计时")
	}
}
