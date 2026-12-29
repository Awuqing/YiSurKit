package identity

import (
	"context"
	"database/sql"
)

// Prune 与调用方的维护事务一起提交。会话按到期时间，挑战按创建时间，两者均含截止秒。
func Prune(ctx context.Context, tx *sql.Tx, sessionUntil, challengeUntil int64) (int, error) {
	sessions, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at<=?", sessionUntil)
	if err != nil {
		return 0, err
	}
	challenges, err := tx.ExecContext(ctx, "DELETE FROM challenges WHERE created_at<=?", challengeUntil)
	if err != nil {
		return 0, err
	}
	n, err := sessions.RowsAffected()
	if err != nil {
		return 0, err
	}
	m, err := challenges.RowsAffected()
	if err != nil {
		return 0, err
	}
	return int(n + m), nil
}
