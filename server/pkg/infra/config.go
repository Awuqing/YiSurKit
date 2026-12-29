// Package infra 仅从部署进程的可信环境组装基础设施。解析不会连接服务或创建文件。
package infra

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/blob"
	"github.com/Awuqing/YiSurKit/server/pkg/cache"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

type Config struct {
	Database storage.Options
	Files    blob.Options
	Cache    cache.Options
}

func (Config) String() string     { return "infra.Config{redacted}" }
func (c Config) GoString() string { return c.String() }

var prefixPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,62}_$`)

// DatabaseFromEnv 读取一个服务的 SQL 配置，允许宿主沿用已有的 SQLite 文件路径。
func DatabaseFromEnv(prefix, sqlitePath string) (storage.Options, error) {
	if !prefixPattern.MatchString(prefix) {
		return storage.Options{}, errors.New("基础设施环境前缀无效")
	}
	opts := storage.Options{Driver: storage.Dialect(strings.ToLower(os.Getenv(prefix + "SQL_DRIVER"))), DSN: os.Getenv(prefix + "SQL_DSN")}
	switch opts.Driver {
	case "":
		opts.Driver = storage.SQLite
	case "postgresql":
		opts.Driver = storage.PostgreSQL
	}
	if opts.Driver == storage.SQLite && opts.DSN == "" {
		opts.DSN = sqlitePath
	}
	return opts, opts.Validate()
}

// RequireEmptyDatabase 供系统安装入口选择只接受独立空库的模式。检查须在首次建表的锁内执行。
func RequireEmptyDatabase(prefix string, driver storage.Dialect) (bool, error) {
	if !prefixPattern.MatchString(prefix) {
		return false, errors.New("基础设施环境前缀无效")
	}
	name := prefix + "SQL_REQUIRE_EMPTY"
	switch os.Getenv(name) {
	case "", "0":
		return false, nil
	case "1":
		if driver != storage.MySQL && driver != storage.PostgreSQL {
			return false, errors.New(name + " 仅用于 MySQL 或 PostgreSQL 空库")
		}
		return true, nil
	default:
		return false, errors.New(name + " 只接受 0 或 1")
	}
}

// FromEnv 的 prefix 包含末尾的下划线，例如 YISURKIT_。不读取宿主已有的 DB 设置。
func FromEnv(prefix, dataDir string) (Config, error) {
	if !prefixPattern.MatchString(prefix) || dataDir == "" {
		return Config{}, errors.New("基础设施环境前缀或数据目录无效")
	}
	env := func(key string) string { return os.Getenv(prefix + key) }
	cfg := Config{
		Cache: cache.Options{Addr: env("REDIS_ADDR"), Username: env("REDIS_USERNAME"), Password: env("REDIS_PASSWORD"), Prefix: env("REDIS_PREFIX")},
		Files: blob.Options{Driver: strings.ToLower(env("BLOB_DRIVER"))},
	}
	var err error
	cfg.Database, err = DatabaseFromEnv(prefix, filepath.Join(dataDir, "kit.db"))
	if err != nil {
		return Config{}, err
	}
	if cfg.Cache.Prefix == "" {
		cfg.Cache.Prefix = strings.ToLower(strings.TrimSuffix(prefix, "_"))
	}
	if raw := env("REDIS_DB"); raw != "" {
		idx, err := strconv.ParseUint(raw, 10, 31)
		if err != nil {
			return Config{}, cache.ErrInvalid
		}
		cfg.Cache.DB = int(idx)
	}
	if raw := env("REDIS_TLS"); raw != "" {
		tls, err := strconv.ParseBool(raw)
		if err != nil {
			return Config{}, cache.ErrInvalid
		}
		cfg.Cache.TLS = tls
	}
	if err := cfg.Cache.Validate(); err != nil {
		return Config{}, err
	}
	if cfg.Files.Driver == "" {
		cfg.Files.Driver = "local"
		// 兼容已有 Kit 入口依据 S3_ENDPOINT 启用 S3 的配置。
		if env("S3_ENDPOINT") != "" {
			cfg.Files.Driver = "s3"
		}
	}
	switch cfg.Files.Driver {
	case "local":
		cfg.Files.Dir = env("BLOB_DIR")
		if cfg.Files.Dir == "" {
			cfg.Files.Dir = filepath.Join(dataDir, "files")
		}
	case "s3", "oss", "cos":
		key := strings.ToUpper(cfg.Files.Driver) + "_"
		cfg.Files.Endpoint = env(key + "ENDPOINT")
		cfg.Files.Region = env(key + "REGION")
		cfg.Files.Bucket = env(key + "BUCKET")
		cfg.Files.AccessKey = env(key + "ACCESS_KEY")
		cfg.Files.SecretKey = env(key + "SECRET_KEY")
	default:
		return Config{}, blob.ErrOptions
	}
	if err := cfg.Files.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}
