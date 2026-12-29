package storage

import (
	"context"
	"database/sql/driver"
	"errors"

	"modernc.org/sqlite"
)

// OpenSQLiteConnector 保留调用方的 SQLite DSN，保护 QueryContext 与 Rows 的取消交接。
func OpenSQLiteConnector(dsn string) driver.Connector { return connector{dsn: dsn} }

type connector struct {
	dsn string
}

func (c connector) Driver() driver.Driver { return &sqlite.Driver{} }

func (c connector) Connect(ctx context.Context) (driver.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	conn, err := c.Driver().Open(c.dsn)
	if err != nil {
		return nil, err
	}
	session, ok := conn.(sqliteSession)
	if !ok {
		conn.Close()
		return nil, errors.New("SQLite 驱动缺少连接接口")
	}
	return &queryConn{session}, nil
}

// 保留驱动的事务模式、写入取消、连接检查和会话重置。
type sqliteSession interface {
	driver.Conn
	driver.ConnBeginTx
	driver.ConnPrepareContext
	driver.ExecerContext
	driver.QueryerContext
	driver.Pinger
	driver.SessionResetter
	driver.Validator
}

type queryConn struct{ sqliteSession }

// modernc.org/sqlite v1.39.0 在首行就绪和返回 Rows 之间收到取消时，可能丢失未关闭的
// 行集，复用连接便一直读到旧的 WAL 快照。只保护这一次交接，拿到行集后立即处理取消，
// 后续遍历、关闭与事务回滚仍由 database/sql 根据原请求上下文管理。
func (c *queryConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rows, err := c.sqliteSession.QueryContext(context.WithoutCancel(ctx), query, args)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		if closeErr := rows.Close(); closeErr != nil {
			return nil, closeErr
		}
		return nil, err
	}
	return rows, nil
}
