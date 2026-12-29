// 示例只监听回环地址，使用本地验证码。生产环境请使用受信任的认证与传输配置。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/Awuqing/YiSurKit/server/pkg/app"
	"github.com/Awuqing/YiSurKit/server/pkg/blob"
	"github.com/Awuqing/YiSurKit/server/pkg/infra"
	"github.com/Awuqing/YiSurKit/server/pkg/platform"
	"github.com/gin-gonic/gin"
)

const admin = "19900000001"

func main() {
	data := flag.String("data", "./data", "示例私有目录")
	flag.Parse()
	gin.SetMode(gin.ReleaseMode)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *data); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run(ctx context.Context, dir string) error {
	files, err := blob.NewLocal(filepath.Join(dir, "files"))
	if err != nil {
		return err
	}
	opts, err := infra.DatabaseFromEnv("SAMPLE_", filepath.Join(dir, "kit.db"))
	if err != nil {
		return err
	}
	kit, err := platform.Open(ctx, platform.Config{DataDir: dir, DatabaseOptions: opts, Files: files, Local: true, AdminPhone: admin,
		Modules: []string{"favorites", "gateway"}, Plugins: []platform.Plugin{newFavorites()}})
	if err != nil {
		return err
	}
	defer kit.Close()
	engine, err := router(kit)
	if err != nil {
		return err
	}
	a := app.New()
	a.HTTP(app.Endpoint{Name: "example", Address: "127.0.0.1:9089", Handler: engine, MaxInflight: 64, Probes: true})
	a.Check(kit.Ready)
	a.Worker(kit.RunWorker)
	return a.Run(ctx)
}
