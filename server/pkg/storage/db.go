// Package storage 提供 SQL 连接、事务和迁移基础。普通连接使用驱动原生 SQL，系统连接还支持跨库参数绑定。
package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/lib/pq"
)

type Options struct {
	Driver          Dialect
	DSN             string `json:"-"` // SQLite 为文件路径，其他驱动为原生连接字符串。
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
	ConnMaxIdleTime time.Duration
	ConnectTimeout  time.Duration
}

// 避免将含用户名、口令或证书路径的连接串写进调试日志。
func (o Options) String() string   { return "storage.Options{DSN:redacted}" }
func (o Options) GoString() string { return o.String() }

// Validate 只校验连接选项，不创建数据库文件或访问远端。
func (o Options) Validate() error {
	n, err := o.normalized()
	if err != nil || n.Driver == SQLite {
		return err
	}
	_, err = n.connector()
	return err
}

var (
	ErrOptions = errors.New("数据库配置无效")
	ErrConnect = errors.New("无法连接数据库")
)

// Open 延续原入口，默认使用 SQLite 文件、WAL 和立即写事务。
func Open(ctx context.Context, path string) (*sql.DB, error) {
	return OpenWithOptions(ctx, Options{Driver: SQLite, DSN: path})
}

func (o Options) Open(ctx context.Context) (*sql.DB, error) { return OpenWithOptions(ctx, o) }

func (o Options) normalized() (Options, error) {
	if o.Driver == "" {
		o.Driver = SQLite
	}
	if o.Driver == "postgresql" {
		o.Driver = PostgreSQL
	}
	if !o.Driver.valid() || strings.TrimSpace(o.DSN) == "" || o.MaxOpenConns < 0 || o.MaxIdleConns < 0 || o.ConnMaxLifetime < 0 || o.ConnMaxIdleTime < 0 || o.ConnectTimeout < 0 {
		return Options{}, ErrOptions
	}
	// 漏配驱动时阻止将网络连接串的账号和口令写成 SQLite 文件名。
	if o.Driver == SQLite && !filepath.IsAbs(o.DSN) && (strings.Contains(o.DSN, "://") || strings.ContainsAny(o.DSN, "@=")) {
		return Options{}, ErrOptions
	}
	if o.MaxOpenConns == 0 {
		o.MaxOpenConns = 6
	}
	if o.MaxIdleConns > o.MaxOpenConns {
		return Options{}, ErrOptions
	}
	if o.ConnectTimeout == 0 {
		o.ConnectTimeout = 5 * time.Second
	}
	return o, nil
}

func sqliteConnector(path string) (driver.Connector, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(filepath.Dir(abs), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(abs, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}
	return OpenSQLiteConnector(u.String() + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_txlock=immediate"), nil
}

func (o Options) connector() (driver.Connector, error) {
	return o.makeConnector(false)
}

func (o Options) makeConnector(application bool) (driver.Connector, error) {
	switch o.Driver {
	case SQLite:
		return sqliteConnector(o.DSN)
	case MySQL:
		cfg, err := mysql.ParseDSN(o.DSN)
		if err != nil {
			return nil, ErrOptions
		}
		if application {
			if cfg.DBName == "" || cfg.MultiStatements {
				return nil, ErrOptions
			}
			// 与 SQLite 和 PostgreSQL 一致，未改变字段值的匹配行也算更新成功。
			cfg.ClientFoundRows = true
		}
		cfg.Logger = &mysql.NopLogger{}
		if cfg.Timeout == 0 {
			cfg.Timeout = o.ConnectTimeout
		}
		conn, err := mysql.NewConnector(cfg)
		if err != nil {
			return nil, ErrOptions
		}
		return conn, nil
	case PostgreSQL:
		dsn := o.DSN
		if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
			params, err := pq.ParseURL(dsn)
			if err != nil {
				return nil, ErrOptions
			}
			dsn = params
		}
		// pq 以整秒控制拨号与握手，显式 DSN 选项优先。
		seconds := 1 + int64((o.ConnectTimeout-1)/time.Second)
		conn, err := pq.NewConnector("connect_timeout=" + strconv.FormatInt(seconds, 10) + " " + dsn)
		if err != nil {
			return nil, ErrOptions
		}
		return conn, nil
	default:
		return nil, ErrOptions
	}
}

// OpenWithOptions 建池后主动探活。失败时关闭连接池，不回退到其他数据库。
func OpenWithOptions(ctx context.Context, options Options) (*sql.DB, error) {
	return openPool(ctx, options, false)
}

func openPool(ctx context.Context, options Options, application bool) (*sql.DB, error) {
	return newPool(ctx, options, application, nil)
}

func newPool(ctx context.Context, options Options, application bool, metrics *queryMetrics) (*sql.DB, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	o, err := options.normalized()
	if err != nil {
		return nil, err
	}
	conn, err := o.makeConnector(application)
	if err != nil {
		return nil, err
	}
	if application && (o.Driver != SQLite || metrics != nil) {
		conn = &applicationConnector{Connector: conn, dialect: o.Driver, metrics: metrics}
	}
	db := sql.OpenDB(conn)
	db.SetMaxOpenConns(o.MaxOpenConns)
	if o.MaxIdleConns > 0 {
		db.SetMaxIdleConns(o.MaxIdleConns)
	}
	db.SetConnMaxLifetime(o.ConnMaxLifetime)
	db.SetConnMaxIdleTime(o.ConnMaxIdleTime)
	ping, cancel := context.WithTimeout(ctx, o.ConnectTimeout)
	defer cancel()
	if err = db.PingContext(ping); err != nil {
		db.Close()
		if ping.Err() != nil {
			return nil, ping.Err()
		}
		return nil, ErrConnect
	}
	return db, nil
}

func Write(ctx context.Context, db *sql.DB, fn func(*sql.Tx) error) error {
	return Transaction(ctx, db, nil, fn)
}

// Transaction 在回调返回错误、取消或 panic 时回滚，只有成功完成才提交。
func Transaction(ctx context.Context, db *sql.DB, opts *sql.TxOptions, fn func(*sql.Tx) error) error {
	if parent := currentWork(ctx); parent != nil {
		return parent.join(ctx, db, opts, fn)
	}
	tx, err := db.BeginTx(ctx, opts)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = fn(tx); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return tx.Commit()
}
