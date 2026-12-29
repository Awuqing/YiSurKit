package platform

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

//go:embed identity.mysql.sql
var mysqlIdentity string

//go:embed identity.postgres.sql
var postgresIdentity string

//go:embed schema.mysql.sql
var mysqlSchema string

//go:embed schema.postgres.sql
var postgresSchema string

// InstallDatabase 在宿主共享表就绪后安装或校验系统模块。远程库由宿主在
// storage.WithSchemaLock 内调用，SQLite 可继续在原迁移事务中调用 Install。
func InstallDatabase(ctx context.Context, db *sql.DB, mode string, def Definition) error {
	return installDatabase(ctx, db, mode, def, nil, false)
}

func lockRow(db *sql.DB) string {
	if storage.DialectFor(db) == storage.SQLite {
		return ""
	}
	return " FOR UPDATE"
}

func installDatabase(ctx context.Context, db *sql.DB, mode string, def Definition, store *identity.Store, fresh bool) error {
	if mode != "local" && mode != "production" {
		return errors.New("无效的运行模式")
	}
	d, err := def.withDefaults(nil)
	if err != nil {
		return err
	}
	dialect, err := storage.DialectOf(db)
	if err != nil {
		return err
	}
	if dialect != storage.SQLite {
		if err := migrateSystem(ctx, db, dialect, store == nil, fresh); err != nil {
			return err
		}
	}
	return storage.Write(ctx, db, func(tx *sql.Tx) error {
		if dialect == storage.SQLite {
			var owned, others bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='kit_environment'),
                EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%')`).Scan(&owned, &others); err != nil {
				return err
			}
			if fresh && others {
				return errors.New("请指定独立的空数据库")
			}
			if !owned {
				if store != nil && others {
					return errors.New("请指定独立的空数据库")
				}
				if err := Install(ctx, tx, mode, def); err != nil {
					return err
				}
				return initOwner(ctx, tx, store)
			}
		}
		var saved, key string
		var local []byte
		if err := tx.QueryRowContext(ctx, "SELECT mode,local_secret,owner_key FROM kit_environment"+lockRow(db)).Scan(&saved, &local, &key); err != nil {
			return errors.New("不兼容的数据库，请使用当前系统版本的独立数据库")
		}
		// 迁移先落下待初始化标记。只有整个数据事务提交后，系统才可对外使用。
		if saved == "pending" && dialect != storage.SQLite {
			if err := identity.Updated(tx.ExecContext(ctx, "UPDATE kit_environment SET mode=? WHERE mode='pending'", mode)); err != nil {
				return err
			}
			if err := initOwner(ctx, tx, store); err != nil {
				return err
			}
			return d.seed(ctx, tx)
		}
		if mode != saved || (store == nil) != (key == "") {
			return errors.New("数据库环境或宿主不匹配")
		}
		if store == nil {
			return d.sync(ctx, tx)
		}
		if store.Local {
			store.Secret = local
		}
		if len(store.Secret) < 32 || key != store.OwnerKey() {
			return errors.New("初始管理员或站点密钥不匹配")
		}
		return nil
	})
}

func initOwner(ctx context.Context, tx *sql.Tx, store *identity.Store) error {
	if store == nil {
		return nil
	}
	var local []byte
	if store.Local {
		local = []byte(identity.Random(32))
		store.Secret = local
	}
	if err := identity.Updated(tx.ExecContext(ctx, "UPDATE kit_environment SET local_secret=?,owner_key=?", local, store.OwnerKey())); err != nil {
		return err
	}
	id := identity.ID()
	if _, err := tx.ExecContext(ctx, "INSERT INTO users(id,phone_key,masked_phone,display_name,role,created_at) VALUES(?,?,?,'初始管理员','admin',?)", id, store.OwnerKey(), identity.Mask(store.AdminPhone), store.Clock().Unix()); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO kit_profiles(user_id,unit) VALUES(?,'root')", id)
	return err
}

// 独立库和宿主库使用不同的迁移标识。先校验归属，避免在其他项目中创建迁移表。
func migrateSystem(ctx context.Context, db *sql.DB, dialect storage.Dialect, embedded, fresh bool) error {
	namespace, shared, system := "current_schema()", postgresIdentity, postgresSchema
	if dialect == storage.MySQL {
		namespace, shared, system = "DATABASE()", mysqlIdentity, mysqlSchema
	}
	var total, hosts, environment, history int
	if err := db.QueryRowContext(ctx, `SELECT count(*),
        count(CASE WHEN table_type='BASE TABLE' AND table_name IN ('users','challenges','sessions','idempotency','audit_logs') THEN 1 END),
        count(CASE WHEN table_name='kit_environment' THEN 1 END),
        count(CASE WHEN table_name='kit_migrations' THEN 1 END)
        FROM information_schema.tables WHERE table_schema=`+namespace).Scan(&total, &hosts, &environment, &history); err != nil {
		return err
	}
	if fresh && total != 0 {
		return errors.New("请指定独立的空数据库")
	}
	module := "kit.standalone"
	if embedded {
		if hosts != 5 {
			return errors.New("请先迁移宿主身份和审计表")
		}
		shared, module = "", "kit.embedded"
	}
	if environment != 0 || (!embedded && total != 0) {
		var owned bool
		if history == 0 {
			return errors.New("请指定独立的空数据库")
		}
		if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM kit_migrations WHERE module=? AND version=1)", module).Scan(&owned); err != nil {
			return err
		}
		if !owned {
			return errors.New("数据库环境或宿主不匹配，请使用独立的空数据库")
		}
	}
	return storage.Migrate(ctx, db, module, storage.Migration{Version: 1, SQL: shared + system})
}
