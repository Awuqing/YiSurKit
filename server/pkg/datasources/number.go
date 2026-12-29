package datasources

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// SequenceSchema 由平台迁移安装。独立接入时应在自己的版本化迁移中安装一次。
const SequenceSchema = `CREATE TABLE kit_source_sequences (
 sequence_key VARCHAR(64) PRIMARY KEY,last_number BIGINT NOT NULL
);`

// NumberRule 同一 Key 共享单调递增的计数。日期按 UTC 显示，跨日不重置。
type NumberRule struct {
	Key      string
	Prefix   string
	WithDate bool
	Width    int
}

var numberPrefix = regexp.MustCompile(`^[A-Za-z0-9_-]{0,24}$`)

func (rule NumberRule) Valid() bool {
	return Alias(rule.Key) && numberPrefix.MatchString(rule.Prefix) && rule.Width >= 1 && rule.Width <= 18
}

// NextNumber 在业务事务内分配流水号，事务回滚时分配也回滚。只应在提交后向外发布。
func NextNumber(ctx context.Context, tx *sql.Tx, d storage.Dialect, rule NumberRule, now time.Time) (string, error) {
	if tx == nil || !rule.Valid() {
		return "", ErrInput
	}
	q := "INSERT INTO kit_source_sequences(sequence_key,last_number) VALUES(?,1)"
	switch d {
	case storage.SQLite, storage.PostgreSQL:
		q += " ON CONFLICT(sequence_key) DO UPDATE SET last_number=kit_source_sequences.last_number+1"
	case storage.MySQL:
		q += " ON DUPLICATE KEY UPDATE last_number=last_number+1"
	default:
		return "", ErrConfig
	}
	if _, err := tx.ExecContext(ctx, d.Bind(q), rule.Key); err != nil {
		return "", err
	}
	var value int64
	if err := tx.QueryRowContext(ctx, d.Bind("SELECT last_number FROM kit_source_sequences WHERE sequence_key=?"), rule.Key).Scan(&value); err != nil {
		return "", err
	}
	prefix := rule.Prefix
	if rule.WithDate {
		prefix += now.UTC().Format("20060102")
	}
	return prefix + fmt.Sprintf("%0*d", rule.Width, value), nil
}
