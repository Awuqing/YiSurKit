package outbox

import (
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func migrations(d storage.Dialect) []storage.Migration {
	key, body, engine := "TEXT", "BLOB", ""
	switch d {
	case storage.PostgreSQL:
		key, body = `TEXT COLLATE "C"`, "BYTEA"
	case storage.MySQL:
		key, body, engine = "VARBINARY(191)", "MEDIUMBLOB", " ENGINE=InnoDB"
	}
	// 每步只有一条 DDL。业务键按原始字节区分大小写。
	return []storage.Migration{
		{Version: 1, SQL: `CREATE TABLE kit_outbox (
            topic ` + key + ` NOT NULL, event_key ` + key + ` NOT NULL,
            payload ` + body + ` NOT NULL, state VARCHAR(12) NOT NULL,
            failures INTEGER NOT NULL, ready_at BIGINT NOT NULL,
            lease_token VARCHAR(32) NOT NULL, updated_at BIGINT NOT NULL,
            PRIMARY KEY(topic,event_key)
        )` + engine},
		{Version: 2, SQL: "CREATE INDEX kit_outbox_due ON kit_outbox(topic,state,ready_at,event_key)"},
	}
}

// 只处理本包内部固定语句，问号只作参数占位符。
func (q *Queue) bind(query string) string {
	if q.dialect != storage.PostgreSQL {
		return query
	}
	var b strings.Builder
	for i := 1; ; i++ {
		head, tail, ok := strings.Cut(query, "?")
		b.WriteString(head)
		if !ok {
			return b.String()
		}
		b.WriteString(q.dialect.Placeholder(i))
		query = tail
	}
}

func (q *Queue) insertSQL() string {
	const insert = `INSERT INTO kit_outbox(topic,event_key,payload,state,failures,ready_at,lease_token,updated_at)
        VALUES(?,?,?,'pending',0,?,'',?)`
	if q.dialect == storage.MySQL {
		return insert + " ON DUPLICATE KEY UPDATE event_key=event_key"
	}
	return q.bind(insert + " ON CONFLICT(topic,event_key) DO NOTHING")
}

func (q *Queue) lock(skip bool) string {
	// storage.Open 的 SQLite 事务在开始时即取得写锁。
	if q.dialect == storage.SQLite {
		return ""
	}
	if skip {
		return " FOR UPDATE SKIP LOCKED"
	}
	return " FOR UPDATE"
}
