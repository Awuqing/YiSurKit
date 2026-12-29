package storage

import (
	"database/sql"
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/go-sql-driver/mysql"
	"github.com/lib/pq"
	"modernc.org/sqlite"
)

type Dialect string

const (
	SQLite     Dialect = "sqlite"
	MySQL      Dialect = "mysql"
	PostgreSQL Dialect = "postgres"
)

func (d Dialect) valid() bool { return d == SQLite || d == MySQL || d == PostgreSQL }

func DialectOf(db *sql.DB) (Dialect, error) {
	if db == nil {
		return "", ErrOptions
	}
	switch d := db.Driver().(type) {
	case *applicationDriver:
		return d.connector.dialect, nil
	case *sqlite.Driver:
		return SQLite, nil
	case *mysql.MySQLDriver:
		return MySQL, nil
	case *pq.Driver:
		return PostgreSQL, nil
	default:
		return "", ErrOptions
	}
}

// DialectFor 用于已建立的连接池。未知驱动不默认回退 SQLite。
func DialectFor(db *sql.DB) Dialect {
	d, _ := DialectOf(db)
	return d
}

// IsUniqueViolation 仅识别主键或唯一冲突，外键、检查约束及连接错误交给调用方处理。
func IsUniqueViolation(err error) bool {
	var sq *sqlite.Error
	var my *mysql.MySQLError
	var pg *pq.Error
	return errors.As(err, &sq) && (sq.Code() == 1555 || sq.Code() == 2067) ||
		errors.As(err, &my) && my.Number == 1062 ||
		errors.As(err, &pg) && pg.Code == "23505"
}

// Placeholder 使用从 1 开始的参数位置。不会改写原 SQL 中的引号、注释或 JSON 运算符。
func (d Dialect) Placeholder(position int) string {
	if position < 1 || !d.valid() {
		return ""
	}
	if d == PostgreSQL {
		return "$" + strconv.Itoa(position)
	}
	return "?"
}

var identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Identifier 仅接受单个简单标识符，字段白名单仍由业务层控制。
func (d Dialect) Identifier(name string) (string, error) {
	if !d.valid() || !identifier.MatchString(name) {
		return "", errors.New("SQL 标识符无效")
	}
	if d == MySQL {
		return "\x60" + name + "\x60", nil
	}
	return `"` + name + `"`, nil
}

var ErrPage = errors.New("分页参数无效")

// Paginate 为已按对应方言编写并稳定排序的单条查询追加参数。页号从 1 开始。
func (d Dialect) Paginate(query string, args []any, current, pageSize int) (string, []any, error) {
	base := strings.TrimSpace(query)
	if !d.valid() || base == "" || strings.HasSuffix(base, ";") || current < 1 || pageSize < 1 || int64(current-1) > math.MaxInt64/int64(pageSize) {
		return "", nil, ErrPage
	}
	out := append([]any(nil), args...)
	out = append(out, pageSize, int64(current-1)*int64(pageSize))
	return base + " LIMIT " + d.Placeholder(len(args)+1) + " OFFSET " + d.Placeholder(len(args)+2), out, nil
}
