package main

import (
	"context"
	"database/sql"
	"net/http"

	"github.com/Awuqing/YiSurKit/server/pkg/app"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Kit 继续处理统一身份、权限与审计。示例中 Gin 只额外开放一条无业务数据的公共路由。
func router(kit http.Handler) (*gin.Engine, error) {
	r := gin.New()
	if err := r.SetTrustedProxies(nil); err != nil {
		return nil, err
	}
	r.Any("/v1/*path", gin.WrapH(kit))
	r.GET("/sample/status", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"service": "favorites", "requestId": app.RequestID(c.Request.Context())})
	})
	return r, nil
}

func openORM(pool *sql.DB) (*gorm.DB, error) {
	var driver gorm.Dialector
	switch storage.DialectFor(pool) {
	case storage.SQLite:
		driver = sqlite.Dialector{Conn: pool}
	case storage.MySQL:
		driver = mysql.New(mysql.Config{Conn: pool, SkipInitializeWithVersion: true})
	case storage.PostgreSQL:
		driver = postgres.New(postgres.Config{Conn: pool})
	default:
		return nil, storage.ErrOptions
	}
	// 连接池归 Kit 管理。所有写操作通过 Call.Write 进行，避免嵌套事务。
	return gorm.Open(driver, &gorm.Config{DisableAutomaticPing: true, SkipDefaultTransaction: true, Logger: logger.Default.LogMode(logger.Silent)})
}

// 在当前事务的私有会话上设置 ConnPool，不能改共享的根对象。
func inTx(ctx context.Context, root *gorm.DB, tx *sql.Tx) *gorm.DB {
	db := root.WithContext(ctx)
	db.Statement.ConnPool = tx
	return db
}
