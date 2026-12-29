package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"strings"
)

// OpenApplication 用于本框架系统模块和复用这些模块的宿主。
// 支持 ? 参数、双引号标识符和整数开关。原生数据库应用可继续用 OpenWithOptions。
func OpenApplication(ctx context.Context, opts Options) (*sql.DB, error) {
	return openPool(ctx, opts, true)
}

type applicationConnector struct {
	driver.Connector
	dialect Dialect
	metrics *queryMetrics
}
type applicationDriver struct {
	driver.Driver
	connector *applicationConnector
}

func (c *applicationConnector) Driver() driver.Driver {
	return &applicationDriver{Driver: c.Connector.Driver(), connector: c}
}

// 使用独立于 sql.DB 的会话模式，且保留连接取消、重置与复用接口。
func (c *applicationConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.connect(ctx)
	if c.metrics == nil {
		return conn, err
	}
	if err != nil {
		c.metrics.disconnected.Add(1)
		return nil, err
	}
	return &measuredSession{applicationSession: conn, metrics: c.metrics}, nil
}

func (c *applicationConnector) connect(ctx context.Context) (applicationSession, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	s, ok := conn.(applicationSession)
	if !ok {
		conn.Close()
		return nil, ErrOptions
	}
	if c.dialect == SQLite {
		return s, nil
	}
	if c.dialect == MySQL {
		// 仅初始化应用池的新连接。独立写入和 MySQL 迁移占位必须立即提交，引用约束始终生效。
		if _, err = s.ExecContext(ctx, `SET SESSION autocommit=1, foreign_key_checks=1,
			transaction_isolation='READ-COMMITTED',
			sql_mode=CONCAT_WS(',',NULLIF(@@SESSION.sql_mode,''),'ANSI_QUOTES','PIPES_AS_CONCAT','STRICT_TRANS_TABLES')`, nil); err != nil {
			conn.Close()
			return nil, err
		}
		return s, nil
	}
	return &parameterConn{applicationSession: s}, nil
}

type applicationSession interface {
	driver.Conn
	driver.ConnBeginTx
	driver.ConnPrepareContext
	driver.ExecerContext
	driver.QueryerContext
	driver.Pinger
	driver.SessionResetter
	driver.Validator
}

type parameterConn struct{ applicationSession }

func (c *parameterConn) Prepare(q string) (driver.Stmt, error) {
	return c.applicationSession.Prepare(PostgreSQL.Bind(q))
}
func (c *parameterConn) PrepareContext(ctx context.Context, q string) (driver.Stmt, error) {
	return c.applicationSession.PrepareContext(ctx, PostgreSQL.Bind(q))
}
func (c *parameterConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	if len(args) > 0 {
		q = PostgreSQL.Bind(q)
	}
	return c.applicationSession.ExecContext(ctx, q, args)
}
func (c *parameterConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	if len(args) > 0 {
		q = PostgreSQL.Bind(q)
	}
	return c.applicationSession.QueryContext(ctx, q, args)
}
func (c *parameterConn) CheckNamedValue(v *driver.NamedValue) error {
	// 系统表统一以 0/1 保存布尔开关。pq 的文本协议在布尔表达式中也接受这两个值。
	value, err := driver.DefaultParameterConverter.ConvertValue(v.Value)
	if err != nil {
		return err
	}
	if enabled, ok := value.(bool); ok {
		value = int64(0)
		if enabled {
			value = int64(1)
		}
	}
	v.Value = value
	return nil
}

// WithSchemaLock 保护空库归属检查、DDL 与种子数据的整段安装过程。
// 使用物理专用连接，回调可正常使用容量为 1 的应用连接池。锁随专用连接关闭而释放。
// SQLite 的初始化由已有立即写事务负责。
func WithSchemaLock(ctx context.Context, db *sql.DB, fn func() error) error {
	if db == nil || fn == nil {
		return ErrOptions
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	d, err := DialectOf(db)
	if err != nil {
		return err
	}
	if d == SQLite {
		return fn()
	}
	// 独占池不把持锁会话还给应用池，取消和 panic 也会断开连接。
	pool := db
	if drv, ok := db.Driver().(*applicationDriver); ok {
		pool = sql.OpenDB(drv.connector)
		defer pool.Close()
	} else if db.Stats().MaxOpenConnections == 1 {
		return errors.New("数据库初始化锁需要独立连接，请使用 OpenApplication")
	}
	conn, err := pool.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	// 即使回调被取消也不让可能持有会话锁的连接重新入池。
	defer conn.Raw(func(any) error { return driver.ErrBadConn })
	switch d {
	case MySQL:
		var locked sql.NullInt64
		err = conn.QueryRowContext(ctx, `SELECT GET_LOCK(CONCAT('kit:',LEFT(SHA2(DATABASE(),256),56)),30)`).Scan(&locked)
		if err == nil && (!locked.Valid || locked.Int64 != 1) {
			err = errors.New("数据库初始化正在进行，请稍后重试")
		}
	case PostgreSQL:
		_, err = conn.ExecContext(ctx, `SELECT pg_advisory_lock(1846137953)`)
	}
	if err != nil {
		return err
	}
	return fn()
}

// Bind 将共用 SQL 中的 ? 绑定序号化。PostgreSQL 的 JSON 问号运算符可写为 ??。
// 仅操作语句文本，绝不拼接参数值。原生 $n 参数无需改动。
func (d Dialect) Bind(query string) string {
	if d != PostgreSQL || !strings.Contains(query, "?") {
		return query
	}
	var b strings.Builder
	start, n := 0, 0
	for i := 0; i < len(query); {
		if next := skipToken(query, i, d); next > i {
			i = next
			continue
		}
		if query[i] != '?' {
			i++
			continue
		}
		if strings.HasPrefix(query[i:], "?&") || strings.HasPrefix(query[i:], "?|") && !strings.HasPrefix(query[i:], "?||") {
			i += 2
			continue
		}
		b.WriteString(query[start:i])
		if i+1 < len(query) && query[i+1] == '?' {
			b.WriteByte('?')
			i += 2
		} else {
			n++
			b.WriteString(d.Placeholder(n))
			i++
		}
		start = i
	}
	if start == 0 {
		return query
	}
	b.WriteString(query[start:])
	return b.String()
}
