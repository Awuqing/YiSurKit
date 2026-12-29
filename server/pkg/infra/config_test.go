package infra

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Awuqing/YiSurKit/server/pkg/blob"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const testPrefix = "KIT_INFRA_TEST_"

func TestDefaultsAndLegacyS3(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	t.Setenv(testPrefix+"DB", "host-sql-setting")
	c, err := FromEnv(testPrefix, dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.Database.Driver != storage.SQLite || c.Database.DSN != filepath.Join(dir, "kit.db") || c.Files.Dir != filepath.Join(dir, "files") || c.Cache.Addr != "" {
		t.Fatal("默认配置错误")
	}
	if _, err = os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("解析阶段不得产生本地文件")
	}
	ctx := context.Background()
	db, err := c.Database.Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = c.Files.Open(); err != nil {
		t.Fatal(err)
	}
	cache, err := c.Cache.Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	if cache.Stats(ctx).Backend != "local" {
		t.Fatal("没有 Redis 配置时必须本地运行")
	}
	t.Setenv(testPrefix+"S3_ENDPOINT", "https://store.example.test")
	if _, err = FromEnv(testPrefix, dir); err == nil {
		t.Fatal("不完整 S3 不得回退至本地")
	}
	t.Setenv(testPrefix+"S3_BUCKET", "kit-private")
	t.Setenv(testPrefix+"S3_REGION", "us-east-1")
	t.Setenv(testPrefix+"S3_ACCESS_KEY", "sample-id")
	t.Setenv(testPrefix+"S3_SECRET_KEY", "sample-secret")
	c, err = FromEnv(testPrefix, dir)
	if err != nil || c.Files.Driver != "s3" {
		t.Fatal("旧 S3 配置未识别", err)
	}
}

func TestProviderOptionsAndDebugRedaction(t *testing.T) {
	for _, provider := range []string{"oss", "cos"} {
		t.Run(provider, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv(testPrefix+"BLOB_DRIVER", provider)
			name := testPrefix + strings.ToUpper(provider) + "_"
			t.Setenv(name+"BUCKET", "private-1234567890")
			t.Setenv(name+"REGION", "ap-shanghai")
			t.Setenv(name+"ACCESS_KEY", "synthetic-id")
			t.Setenv(name+"SECRET_KEY", "synthetic-secret")
			t.Setenv(testPrefix+"SQL_DRIVER", "postgresql")
			t.Setenv(testPrefix+"SQL_DSN", "postgres://user:synthetic-db@db.example.test/kit")
			t.Setenv(testPrefix+"REDIS_ADDR", "cache.example.test:6380")
			t.Setenv(testPrefix+"REDIS_PASSWORD", "synthetic-cache")
			t.Setenv(testPrefix+"REDIS_TLS", "true")
			t.Setenv(testPrefix+"REDIS_DB", "4")
			c, err := FromEnv(testPrefix, dir)
			if err != nil {
				t.Fatal(err)
			}
			if c.Database.Driver != storage.PostgreSQL || !c.Cache.TLS || c.Cache.DB != 4 || c.Cache.Prefix != "kit_infra_test" {
				t.Fatal("没有读取部署配置")
			}
			obj, err := c.Files.Open()
			if err != nil {
				t.Fatal(err)
			}
			switch obj.(type) {
			case *blob.OSS:
				if provider != "oss" {
					t.Fatal("OSS 适配不匹配")
				}
			case *blob.COS:
				if provider != "cos" {
					t.Fatal("COS 适配不匹配")
				}
			default:
				t.Fatal("远端存储退回本地")
			}
			for _, v := range []any{c, c.Files, c.Database, c.Cache} {
				raw, err := json.Marshal(v)
				if err != nil {
					t.Fatal(err)
				}
				all := fmt.Sprintf("%v %+v %#v %s", v, v, v, raw)
				if strings.Contains(all, "synthetic") || strings.Contains(all, ".example.test") {
					t.Fatal("调试或 JSON 字段泄漏部署凭据")
				}
			}
		})
	}
}

func TestIncompleteOptions(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct{ key, value string }{
		{"BLOB_DRIVER", "gcs"}, {"BLOB_DRIVER", "cos"}, {"REDIS_ADDR", "127.0.0.1"},
		{"REDIS_DB", "-1"}, {"REDIS_TLS", "required"}, {"REDIS_PASSWORD", "unused"},
		{"SQL_DRIVER", "unexpected"}, {"SQL_DRIVER", "mysql"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			t.Setenv(testPrefix+tc.key, tc.value)
			if _, err := FromEnv(testPrefix, dir); err == nil {
				t.Fatal("无效配置未报错")
			}
		})
	}
}
