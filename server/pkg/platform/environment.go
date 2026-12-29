package platform

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func (cfg *Config) selectEnvironment() error {
	if cfg.Local {
		if cfg.Environment == "" {
			cfg.Environment = "development"
		}
		if cfg.Environment == "development" || cfg.Environment == "test" {
			return nil
		}
	} else {
		if cfg.Environment == "" {
			cfg.Environment = "production"
		}
		if cfg.Environment == "production" || cfg.Environment == "staging" {
			return nil
		}
	}
	return errors.New("本地模式请选择 development 或 test，正式服务请选择 staging 或 production")
}

var wrongEnvironment = errors.New("数据库已绑定其他部署环境，请为当前环境使用独立数据库")

// 在执行迁移、同步权限和写入默认值前核对已有标记。首次安装在空库校验通过后绑定。
func (cfg Config) checkEnvironment(ctx context.Context, db *sql.DB) error {
	if cfg.Mode != Single {
		return nil
	}
	q := "SELECT EXISTS(SELECT 1 FROM information_schema.tables WHERE table_schema=current_schema() AND table_name='kit_deployment')"
	switch storage.DialectFor(db) {
	case storage.SQLite:
		q = "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='kit_deployment')"
	case storage.MySQL:
		q = "SELECT EXISTS(SELECT 1 FROM information_schema.tables WHERE table_schema=database() AND table_name='kit_deployment')"
	}
	var exists bool
	if e := db.QueryRowContext(ctx, q).Scan(&exists); e != nil || !exists {
		return e
	}
	var value string
	if e := db.QueryRowContext(ctx, "SELECT stage FROM kit_deployment WHERE id=1").Scan(&value); e != nil {
		return e
	}
	if value != cfg.Environment {
		return wrongEnvironment
	}
	return nil
}

func (cfg Config) bindEnvironment(ctx context.Context, db *sql.DB) error {
	if cfg.Mode != Single {
		return nil
	}
	if err := storage.Migrate(ctx, db, "kit.deployment", storage.Migration{Version: 1, SQL: "CREATE TABLE kit_deployment(id INTEGER PRIMARY KEY,stage VARCHAR(20) NOT NULL);"}); err != nil {
		return err
	}
	return storage.Write(ctx, db, func(tx *sql.Tx) error {
		var value string
		err := tx.QueryRowContext(ctx, "SELECT stage FROM kit_deployment WHERE id=1"+lockRow(db)).Scan(&value)
		if errors.Is(err, sql.ErrNoRows) {
			_, err = tx.ExecContext(ctx, "INSERT INTO kit_deployment(id,stage) VALUES(1,?)", cfg.Environment)
			return err
		}
		if err != nil {
			return err
		}
		if value != cfg.Environment {
			return wrongEnvironment
		}
		return nil
	})
}
