package storage

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"testing"
)

func TestWithin(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "example.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("CREATE TABLE entries(item INTEGER)"); err != nil {
		t.Fatal(err)
	}
	count := func() int {
		var n int
		if err := db.QueryRow("SELECT COUNT(*) FROM entries").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	add := func(tx *sql.Tx) error { _, err := tx.Exec("INSERT INTO entries VALUES(1)"); return err }
	var saved context.Context
	var hooks []int
	marker := errors.New("test signal")
	hook := func(c context.Context) error {
		if currentWork(c) != nil {
			return ErrTransactionScope
		}
		hooks = append(hooks, count())
		return nil
	}
	err = Within(ctx, db, func(c context.Context, outer *sql.Tx) error {
		saved = c
		if e := AfterCommit(c, hook); e != nil {
			return e
		}
		if e := Write(c, db, add); e != nil {
			return e
		}
		return Within(c, db, func(c context.Context, inner *sql.Tx) error {
			if inner != outer || len(hooks) != 0 {
				t.Fatal("未共享事务")
			}
			if e := AfterCommit(c, func(context.Context) error { return marker }); e != nil {
				return e
			}
			if e := AfterCommit(c, func(context.Context) error { panic("private") }); e != nil {
				return e
			}
			if e := AfterCommit(c, hook); e != nil {
				return e
			}
			return add(inner)
		})
	})
	var committed *CommittedError
	if !errors.As(err, &committed) || !errors.Is(err, marker) || !slices.Equal(hooks, []int{2, 2}) {
		t.Fatal(err, hooks)
	}
	if !errors.Is(AfterCommit(saved, hook), ErrNoTransaction) || !errors.Is(Write(saved, db, add), ErrNoTransaction) {
		t.Fatal("不能复用已结束的事务")
	}
	for _, scenario := range []string{"inner", "cancel", "panic", "options", "foreign"} {
		t.Run(scenario, func(t *testing.T) {
			err = Within(ctx, db, func(c context.Context, outer *sql.Tx) error {
				if e := AfterCommit(c, hook); e != nil {
					return e
				}
				if e := add(outer); e != nil {
					return e
				}
				switch scenario {
				case "inner":
					_ = Within(c, db, func(context.Context, *sql.Tx) error { return marker })
				case "cancel":
					child, cancel := context.WithCancel(c)
					cancel()
					_ = Write(child, db, add)
				case "panic":
					func() { defer func() { _ = recover() }(); _ = Write(c, db, func(*sql.Tx) error { panic("test") }) }()
				case "options":
					_ = Transaction(c, db, &sql.TxOptions{ReadOnly: true}, add)
				case "foreign":
					_ = Write(c, &sql.DB{}, add)
				}
				return nil
			})
			if !errors.Is(err, ErrRollbackOnly) || count() != 2 || len(hooks) != 2 {
				t.Fatal("嵌套失败不应提交", err, hooks)
			}
		})
	}
}
