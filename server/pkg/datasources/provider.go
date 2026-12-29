package datasources

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// Provider 只在进程装配时注入。前端不能传入连接串、驱动包、SQL 或连接地址。
type Provider struct {
	Key, Title string
	Open       func(context.Context, storage.Options) (Backend, error)
}
type Backend interface {
	Ping(context.Context) error
	Stats() sql.DBStats
	Read(context.Context, func(Reader) error) error
	Close() error
}

// Reader 的两个方法在同一次 Read 内调用。列的顺序与清单一致，返回每列是否为数值。
// 筛选值只能作精确匹配。实现必须在查询端限制行数和投影，逐行调用 yield 并传播其错误。
type Reader interface {
	Describe(ctx context.Context, table string, columns []string) (numeric []bool, err error)
	Select(ctx context.Context, query Selection, yield func([]sql.NullString) error) error
}
type Selection struct {
	Table         string
	Columns       []string
	Where         []p.SourceValue
	Limit, Offset int
}

var builtins = []p.SourceOption{{Key: "sqlite", Title: "SQLite"}, {Key: "mysql", Title: "MySQL"}, {Key: "postgres", Title: "PostgreSQL"}}

func NewPoolsWithProviders(env func(string) string, extra ...Provider) (*Pools, error) {
	m := &Pools{env: env, active: map[string]*Connection{}, providers: map[string]Provider{}, options: slices.Clone(builtins)}
	for _, v := range extra {
		if !Alias(v.Key) || strings.TrimSpace(v.Title) == "" || len(v.Title) > 120 || v.Open == nil || slices.ContainsFunc(m.options, func(x p.SourceOption) bool { return x.Key == v.Key }) {
			return nil, ErrConfig
		}
		m.providers[v.Key] = v
		m.options = append(m.options, p.SourceOption{Key: v.Key, Title: v.Title})
	}
	return m, nil
}
func (m *Pools) Drivers() []p.SourceOption         { return slices.Clone(m.options) }
func (m *Pools) CheckNode(node p.SourceNode) error { return checkNode(node, m.options) }

func maskError(err error) error {
	if err == nil {
		return nil
	}
	for _, kind := range []error{ErrConfig, ErrSchema, ErrInput, ErrSize} {
		if errors.Is(err, kind) {
			return kind
		}
	}
	return ErrOffline
}
