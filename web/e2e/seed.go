// 仅供浏览器验收。先在独占空库初始化本地系统，然后建立有历史记录的样表。
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Awuqing/YiSurKit/server/pkg/blob"
	"github.com/Awuqing/YiSurKit/server/pkg/infra"
	"github.com/Awuqing/YiSurKit/server/pkg/platform"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func main() {
	if len(os.Args) != 2 || os.Getenv("YISURKIT_GENERATOR_FIXTURE") != "1" {
		panic("仅供临时生成器测试")
	}
	if err := seed(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, "请为生成器测试准备独立空库")
		os.Exit(1)
	}
}
func seed(dir string) error {
	ctx := context.Background()
	opts, err := infra.DatabaseFromEnv("YISURKIT_", filepath.Join(dir, "kit.db"))
	if err != nil {
		return err
	}
	if opts.Driver == storage.SQLite {
		if opts.DSN != filepath.Join(dir, "kit.db") {
			return storage.ErrOptions
		}
		if _, err = os.Lstat(opts.DSN); !os.IsNotExist(err) {
			return storage.ErrOptions
		}
	}
	local, err := blob.NewLocal(filepath.Join(dir, "files"))
	if err != nil {
		return err
	}
	cfg := platform.Config{DatabaseOptions: opts, Files: local, AdminPhone: "19900000001", Local: true, RequireEmptyDatabase: opts.Driver != storage.SQLite}
	app, err := platform.Open(ctx, cfg)
	if err != nil {
		return err
	}
	if err = app.Close(); err != nil {
		return err
	}
	db, err := storage.OpenApplication(ctx, opts)
	if err != nil {
		return err
	}
	defer db.Close()
	id := map[storage.Dialect]string{storage.SQLite: "INTEGER PRIMARY KEY AUTOINCREMENT", storage.MySQL: "BIGINT PRIMARY KEY AUTO_INCREMENT", storage.PostgreSQL: "BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY"}[opts.Driver]
	for _, statement := range []string{
		"CREATE TABLE books(id " + id + ",book_name VARCHAR(72) NOT NULL UNIQUE,stock BIGINT NOT NULL,notes TEXT)",
		"INSERT INTO books(book_name,stock,notes) VALUES('旧书',7,'原表有记录')",
		"CREATE TABLE draft (code VARCHAR(20) PRIMARY KEY, label VARCHAR(40))",
	} {
		if _, err = db.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	switch opts.Driver {
	case storage.MySQL:
		_, err = db.ExecContext(ctx, "ALTER TABLE books COMMENT='图书管理', MODIFY COLUMN book_name VARCHAR(72) NOT NULL COMMENT '图书名称'")
	case storage.PostgreSQL:
		_, err = db.ExecContext(ctx, "COMMENT ON TABLE books IS '图书管理'")
		if err == nil {
			_, err = db.ExecContext(ctx, "COMMENT ON COLUMN books.book_name IS '图书名称'")
		}
	}
	if err != nil {
		return err
	}
	for i := 0; i < 34; i++ {
		if _, err = db.ExecContext(ctx, fmt.Sprintf("CREATE TABLE goods%02d (id INTEGER PRIMARY KEY,title VARCHAR(48))", i)); err != nil {
			return err
		}
	}
	return nil
}
