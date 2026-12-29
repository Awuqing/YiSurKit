package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func TestServicesDatabase(t *testing.T) {
	// 只解析部署配置，不访问外部服务。
	for _, key := range []string{"ADMIN_PHONE", "BLOB_DRIVER", "BLOB_DIR", "S3_ENDPOINT", "REDIS_ADDR", "REDIS_DB", "REDIS_TLS", "REDIS_PREFIX", "REDIS_USERNAME", "REDIS_PASSWORD"} {
		t.Setenv("YISURKIT_"+key, "")
	}
	t.Setenv("YISURKIT_SQL_REQUIRE_EMPTY", "")
	dir := t.TempDir()
	for _, tc := range []struct {
		driver, dsn string
		want        storage.Dialect
	}{
		{"", "", storage.SQLite},
		{"mysql", "unit@tcp(127.0.0.1:3306)/sample", storage.MySQL},
		{"postgresql", "postgresql://127.0.0.1/sample", storage.PostgreSQL},
	} {
		t.Setenv("YISURKIT_SQL_DRIVER", tc.driver)
		t.Setenv("YISURKIT_SQL_DSN", tc.dsn)
		if tc.want != storage.SQLite {
			t.Setenv("YISURKIT_SQL_REQUIRE_EMPTY", "1")
		}
		cfg, err := services(context.Background(), dir, true)
		if err != nil {
			t.Fatal(err)
		}
		_ = cfg.Cache.Close()
		dsn := tc.dsn
		if tc.want == storage.SQLite {
			dsn = filepath.Join(dir, "kit.db")
		}
		if cfg.RequireEmptyDatabase != (tc.want != storage.SQLite) || cfg.Database != "" || cfg.DatabaseOptions.Driver != tc.want || cfg.DatabaseOptions.DSN != dsn {
			t.Errorf("系统数据库选项没有按部署配置传递 %s", tc.want)
		}
	}
	t.Setenv("YISURKIT_SQL_DRIVER", "mysql")
	t.Setenv("YISURKIT_SQL_DSN", "")
	if cfg, err := services(context.Background(), dir, true); err == nil {
		_ = cfg.Cache.Close()
		t.Fatal("缺少原生连接串时不应静默创建 SQLite 文件")
	}
}
