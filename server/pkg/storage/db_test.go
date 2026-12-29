package storage

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
)

func TestMigrationsAndAtomicWrite(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	one := Migration{Version: 1, SQL: "CREATE TABLE inventory(items INTEGER NOT NULL)"}
	two := Migration{Version: 2, SQL: "INSERT INTO inventory VALUES(5)"}
	if err = Migrate(ctx, db, "inventory", one, Migration{2, "INSERT INTO unknown VALUES(1)"}); err == nil {
		t.Fatal("错误迁移应回滚")
	}
	for i := 0; i < 2; i++ {
		if err = Migrate(ctx, db, "inventory", one, two); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range [][]Migration{{one}, {{Version: 1, SQL: "SELECT 1"}, two}, {one, two, {Version: 4, SQL: "SELECT 1"}}} {
		if err = Migrate(ctx, db, "inventory", bad...); err == nil {
			t.Fatal("应拒绝降级、改写或跳过版本")
		}
	}
	want := errors.New("冲突")
	err = Write(ctx, db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE inventory SET items=99"); err != nil {
			return err
		}
		return want
	})
	if !errors.Is(err, want) {
		t.Fatal(err)
	}
	var sum int
	if err = db.QueryRowContext(ctx, "SELECT SUM(items) FROM inventory").Scan(&sum); err != nil || sum != 5 {
		t.Fatalf("回滚失败，余额 %d, %v", sum, err)
	}
}
