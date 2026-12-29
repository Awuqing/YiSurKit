package identity

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// Once 仅持久化资源编号。重试时按当前访问权限读取资源，不能重复返回一次性明文。
func (s *Store) Once(ctx context.Context, uid, op, key string, req any, reserve func(*sql.Tx) (string, error)) (string, error) {
	if len(key) < 16 || len(key) > 128 {
		return "", ErrKey
	}
	body, e := json.Marshal(req)
	if e != nil {
		return "", e
	}
	hash := Digest(string(body))
	var id string
	e = storage.Write(ctx, s.DB, func(tx *sql.Tx) error {
		// 先占用唯一键再执行回调。并发请求等待首次提交，失败回滚时不留下空回执。
		suffix := ` ON CONFLICT(user_id,operation,"key") DO NOTHING`
		if storage.DialectFor(s.DB) == storage.MySQL {
			suffix = " ON DUPLICATE KEY UPDATE resource_id=resource_id"
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO idempotency(user_id,operation,"key",digest,resource_id,created_at) VALUES(?,?,?,?,'',?)`+suffix, uid, op, key, hash, s.now()); err != nil {
			return err
		}
		var saved string
		const where = ` WHERE user_id=? AND operation=? AND "key"=?`
		err := tx.QueryRowContext(ctx, "SELECT resource_id,digest FROM idempotency"+where+s.lockRow(), uid, op, key).Scan(&id, &saved)
		if err != nil {
			return err
		}
		if saved != hash {
			return ErrConflict
		}
		if id != "" {
			return nil
		}
		id, err = reserve(tx)
		if err != nil {
			return err
		}
		if id == "" {
			return fmt.Errorf("empty resource id for %s", op)
		}
		return Updated(tx.ExecContext(ctx, "UPDATE idempotency SET resource_id=?"+where+" AND resource_id=''", id, uid, op, key))
	})
	return id, e
}
