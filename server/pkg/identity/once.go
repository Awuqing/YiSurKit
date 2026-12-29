package identity

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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
		var saved string
		err := tx.QueryRowContext(ctx, "SELECT resource_id,digest FROM idempotency WHERE user_id=? AND operation=? AND key=?", uid, op, key).Scan(&id, &saved)
		if err == nil {
			if saved != hash {
				return ErrConflict
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		id, err = reserve(tx)
		if err != nil {
			return err
		}
		if id == "" {
			return fmt.Errorf("empty resource id for %s", op)
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO idempotency VALUES(?,?,?,?,?,?)", uid, op, key, hash, id, s.now())
		return err
	})
	return id, e
}
