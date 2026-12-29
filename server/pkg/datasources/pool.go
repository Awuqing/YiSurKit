// Package datasources 将外部数据库限制在部署清单和只读查询内。
package datasources

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
	"github.com/go-sql-driver/mysql"
)

var (
	ErrConfig  = errors.New("请核对连接别名、驱动、池参数和部署环境的表字段清单")
	ErrOffline = errors.New("数据源连接或只读查询失败，请检查连接与读取权限")
	ErrSchema  = errors.New("仅允许清单中的普通表和可读字段，请检查表结构或重新选择字段")
	ErrInput   = errors.New("请检查筛选字段、参数或分页范围")
	ErrSize    = errors.New("查询结果过大，请缩小字段或记录范围")
	ident      = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
	internal   = regexp.MustCompile(`^(kit|sqlite|pg|sys|system|mysql|admin|auth|oauth|sso|rbac|audit|gen|generated|flyway|alembic|goose|django|schema|information_schema)(_|$)|(^|_)(migrations?|sessions?|challenges?|accounts?|keys?|users?|roles?|permissions?)(_|$)`)
	sensitive  = regexp.MustCompile(`password|passwd|secret|credential|private_?key|api_?key|access_?key|token|(^|_)(pwd|salt|otp|pin|recovery_code|verification_code|id_card)(_|$)`)
)

func Alias(key string) bool { return ident.MatchString(key) && len(key) <= 40 }

func CheckNode(node p.SourceNode) error {
	return checkNode(node, builtins)
}
func checkNode(node p.SourceNode, drivers []p.SourceOption) error {
	if !Alias(node.Key) || !slices.ContainsFunc(drivers, func(v p.SourceOption) bool { return v.Key == node.Driver }) || node.MaxOpen < 1 || node.MaxOpen > 32 || node.MaxIdle < 0 || node.MaxIdle > node.MaxOpen || node.Lifetime < 30 || node.Lifetime > 3600 || node.Timeout < 1 || node.Timeout > 10 {
		return ErrConfig
	}
	return nil
}

type allowList map[string][]string

func parseAllow(raw string) (allowList, error) {
	list := allowList{}
	if len(raw) > 16<<10 || raw == "" {
		return nil, ErrConfig
	}
	for _, entry := range strings.Split(raw, ";") {
		table, columns, found := strings.Cut(strings.TrimSpace(entry), ":")
		if !found || !ident.MatchString(table) || internal.MatchString(table) || sensitive.MatchString(table) || list[table] != nil || len(list) >= 32 {
			return nil, ErrConfig
		}
		for _, column := range strings.Split(columns, ",") {
			key := strings.TrimSpace(column)
			if !ident.MatchString(key) || sensitive.MatchString(key) || slices.Contains(list[table], key) || len(list[table]) >= 64 {
				return nil, ErrConfig
			}
			list[table] = append(list[table], key)
		}
	}
	return list, nil
}

type sourceConfig struct {
	provider  Provider
	opts      storage.Options
	tables    allowList
	signature [32]byte
}

func (m *Pools) config(node p.SourceNode) (sourceConfig, error) {
	var c sourceConfig
	env := m.env
	if err := m.CheckNode(node); err != nil || env == nil {
		return c, ErrConfig
	}
	prefix := "SOURCE_" + strings.ToUpper(node.Key) + "_"
	driver, dsn, raw := env(prefix+"DRIVER"), env(prefix+"DSN"), env(prefix+"TABLES")
	if driver != node.Driver || strings.TrimSpace(dsn) == "" {
		return c, ErrConfig
	}
	list, err := parseAllow(raw)
	if err != nil {
		return c, err
	}
	c.tables = list
	c.provider = m.providers[driver]
	c.opts = storage.Options{Driver: storage.Dialect(driver), DSN: dsn, MaxOpenConns: node.MaxOpen, MaxIdleConns: node.MaxIdle, ConnMaxLifetime: time.Duration(node.Lifetime) * time.Second, ConnectTimeout: time.Duration(node.Timeout) * time.Second}
	switch c.opts.Driver {
	case storage.SQLite:
		if !filepath.IsAbs(dsn) {
			return c, ErrConfig
		}
		if st, e := os.Stat(dsn); e != nil || !st.Mode().IsRegular() || st.Size() == 0 {
			return c, ErrOffline
		}
	case storage.MySQL:
		v, e := mysql.ParseDSN(dsn)
		if e != nil || v.DBName == "" || v.MultiStatements || v.AllowAllFiles {
			return c, ErrConfig
		}
	}
	// DSN 或清单变更后隔离旧池和旧缓存，摘要不对外暴露。
	value, _ := json.Marshal([]any{node, dsn, raw})
	c.signature = sha256.Sum256(value)
	return c, nil
}

type Connection struct {
	backend   Backend
	db        *sql.DB
	d         storage.Dialect
	allowed   allowList
	signature [32]byte
}

func (c *Connection) Version() [32]byte { return c.signature }
func (c *Connection) Stats() sql.DBStats {
	if c.backend != nil {
		return c.backend.Stats()
	}
	return c.db.Stats()
}
func (c *Connection) Ping(ctx context.Context) error {
	if c.backend != nil {
		return maskError(c.backend.Ping(ctx))
	}
	if err := c.db.PingContext(ctx); err != nil {
		return ErrOffline
	}
	return nil
}
func (c *Connection) Close() error {
	if c.backend != nil {
		return maskError(c.backend.Close())
	}
	return c.db.Close()
}

func connect(ctx context.Context, c sourceConfig) (*Connection, error) {
	opts := c.opts
	if c.provider.Open != nil {
		ctx, cancel := context.WithTimeout(ctx, opts.ConnectTimeout)
		defer cancel()
		backend, err := c.provider.Open(ctx, opts)
		if err != nil {
			return nil, maskError(err)
		}
		if backend == nil {
			return nil, ErrOffline
		}
		if err = backend.Ping(ctx); err != nil {
			_ = backend.Close()
			return nil, maskError(err)
		}
		return &Connection{backend: backend, d: opts.Driver, allowed: c.tables, signature: c.signature}, nil
	}
	var db *sql.DB
	var err error
	if opts.Driver == storage.SQLite {
		u := url.URL{Scheme: "file", Path: filepath.ToSlash(opts.DSN)}
		db = sql.OpenDB(storage.OpenSQLiteConnector(u.String() + "?mode=ro&_pragma=query_only(1)&_pragma=trusted_schema(0)&_pragma=busy_timeout(1000)"))
		db.SetMaxOpenConns(opts.MaxOpenConns)
		db.SetConnMaxLifetime(opts.ConnMaxLifetime)
		if err = db.PingContext(ctx); err != nil {
			db.Close()
			return nil, ErrOffline
		}
	} else {
		db, err = storage.OpenWithOptions(ctx, opts)
		if err != nil {
			return nil, ErrOffline
		}
	}
	db.SetMaxIdleConns(opts.MaxIdleConns)
	return &Connection{db: db, d: opts.Driver, allowed: c.tables, signature: c.signature}, nil
}

// Probe 独立测试尚未保存的设置，不替换运行中的连接池。
func Probe(ctx context.Context, node p.SourceNode, env func(string) string) (p.SourceProbe, error) {
	return NewPools(env).Probe(ctx, node)
}
func (m *Pools) Probe(ctx context.Context, node p.SourceNode) (p.SourceProbe, error) {
	start := time.Now()
	cfg, err := m.config(node)
	if err != nil {
		return p.SourceProbe{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, cfg.opts.ConnectTimeout)
	defer cancel()
	c, err := connect(ctx, cfg)
	if err != nil {
		return p.SourceProbe{}, err
	}
	defer c.Close()
	tables, err := c.Tables(ctx)
	return p.SourceProbe{Tables: tables, ElapsedMs: time.Since(start).Milliseconds()}, err
}

type Pools struct {
	providers map[string]Provider
	options   []p.SourceOption
	mu        sync.Mutex
	env       func(string) string
	active    map[string]*Connection
}

func NewPools(env func(string) string) *Pools {
	m, _ := NewPoolsWithProviders(env)
	return m
}
func (m *Pools) Get(ctx context.Context, node p.SourceNode) (*Connection, error) {
	if !node.Enabled {
		return nil, ErrConfig
	}
	cfg, err := m.config(node)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	old := m.active[node.Key]
	closed := m.active == nil
	m.mu.Unlock()
	if closed {
		return nil, ErrOffline
	}
	if old != nil && old.signature == cfg.signature {
		return old, nil
	}
	fresh, err := connect(ctx, cfg)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	if m.active == nil {
		m.mu.Unlock()
		fresh.Close()
		return nil, ErrOffline
	}
	current := m.active[node.Key]
	if current != old {
		m.mu.Unlock()
		fresh.Close()
		if current != nil && current.signature == cfg.signature {
			return current, nil
		}
		return nil, ErrOffline
	}
	m.active[node.Key] = fresh
	m.mu.Unlock()
	if old != nil {
		old.Close()
	}
	return fresh, nil
}

func (m *Pools) Drop(key string) {
	m.mu.Lock()
	old := m.active[key]
	delete(m.active, key)
	m.mu.Unlock()
	if old != nil {
		old.Close()
	}
}
func (m *Pools) Close() {
	m.mu.Lock()
	active := m.active
	m.active = nil
	m.mu.Unlock()
	for _, c := range active {
		c.Close()
	}
}
