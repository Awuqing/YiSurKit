package storage

import (
	"context"
	"database/sql"
	"errors"
)

type Reader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}
type Scanner interface{ Scan(...any) error }

// List 仅接收调用者定义的 SQL，所有外部值均通过 args 绑定。
func List[T any](ctx context.Context, db Reader, query string, args []any, scan func(Scanner) (T, error)) ([]T, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]T, 0)
	for rows.Next() {
		item, e := scan(rows)
		if e != nil {
			return nil, e
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// Page 同时支持按页和按偏移量读取。查询语句和排序片段由业务静态定义。
func Page[T any](ctx context.Context, db Reader, dialect Dialect, countSQL, query string, args []any, limit, offset int, scan func(Scanner) (T, error)) ([]T, int, error) {
	if !dialect.valid() || limit < 1 || limit > 10000 || offset < 0 {
		return nil, 0, errors.New("无效的分页范围")
	}
	var total int
	if err := db.QueryRowContext(ctx, countSQL, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	suffix := " LIMIT " + dialect.Placeholder(len(args)+1) + " OFFSET " + dialect.Placeholder(len(args)+2)
	items, err := List(ctx, db, query+suffix, append(args[:len(args):len(args)], limit, offset), scan)
	return items, total, err
}

// PageApplication 分页时保持问号占位符，OpenApplication 会在执行时统一绑定 PostgreSQL 参数。
// 同样适用于该连接池开启的事务。
func PageApplication[T any](ctx context.Context, db Reader, countSQL, query string, args []any, limit, offset int, scan func(Scanner) (T, error)) ([]T, int, error) {
	return Page(ctx, db, SQLite, countSQL, query, args, limit, offset, scan)
}
