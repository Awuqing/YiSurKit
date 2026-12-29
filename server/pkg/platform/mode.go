package platform

import (
	"context"
	"database/sql"
	"errors"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// Mode 决定服务是否承担平台职责。租户实例只能由平台登记后创建。
type Mode string

const (
	Single     Mode = "single"
	Platform   Mode = "platform"
	tenantMode Mode = "tenant"
)

func (cfg *Config) validateMode() error {
	if cfg.Mode == "" {
		cfg.Mode = Single
	}
	if cfg.tenantID != "" && cfg.TenantKey != "" && cfg.Mode == Single {
		cfg.Mode = tenantMode
		return nil
	}
	if cfg.TenantKey != "" || cfg.tenantID != "" {
		return errors.New("租户只能由平台开通")
	}
	switch cfg.Mode {
	case Single:
		return nil
	case Platform:
		if cfg.DataDir != "" {
			return nil
		}
		return errors.New("平台模式需要指定数据目录")
	default:
		return errors.New("运行模式仅支持 single 或 platform")
	}
}

// 在迁移和同步菜单之前核对归属。不能把既有的平台或租户库当普通后台打开。
func (cfg Config) checkMode(ctx context.Context, db *sql.DB) error {
	if cfg.Mode == tenantMode {
		return nil
	}
	source := `information_schema.tables WHERE table_schema=current_schema() AND table_name`
	switch storage.DialectFor(db) {
	case storage.SQLite:
		source = `sqlite_schema WHERE type='table' AND name`
	case storage.MySQL:
		source = `information_schema.tables WHERE table_schema=DATABASE() AND table_name`
	}
	var isPlatform, isTenant bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+source+"='kit_tenants'),EXISTS(SELECT 1 FROM "+source+"='kit_instance')").Scan(&isPlatform, &isTenant); err != nil {
		return err
	}
	if isTenant {
		return errors.New("该数据库属于独立租户，请通过平台启动")
	}
	if isPlatform && cfg.Mode != Platform {
		return errors.New("该数据库属于租户平台，请使用 -mode platform")
	}
	return nil
}
