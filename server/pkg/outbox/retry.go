package outbox

import (
	"context"
	"database/sql"
)

// Retry 仅重启已隔离的消息，事件键与正文保持不变。应与人工补偿的审计记录一同提交。
func (q *Queue) Retry(ctx context.Context, tx *sql.Tx, key string) error {
	if tx == nil || !validKey(key) {
		return ErrInvalid
	}
	now := q.now().UnixMilli()
	r, err := tx.ExecContext(ctx, q.bind("UPDATE kit_outbox SET state='pending',ready_at=?,updated_at=?,failures=0 WHERE topic=? AND event_key=? AND state='dead' AND lease_token=''"), now, now, q.topic, key)
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrNotPending
	}
	return nil
}
