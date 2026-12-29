package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"

	"github.com/Awuqing/YiSurKit/server/internal/assembly"
	"github.com/Awuqing/YiSurKit/server/pkg/platform"
)

func main() {
	if len(os.Args) != 4 || os.Args[1] != "verify" && os.Args[1] != "drill" {
		fmt.Fprintln(os.Stderr, "用法：kitbackup verify|drill 快照编号 密文SHA256")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	cfg := platform.Config{Plugins: assembly.Plugins, SourceProviders: assembly.SourceProviders, AdminPhone: os.Getenv("YISURKIT_ADMIN_PHONE"), Secret: []byte(os.Getenv("YISURKIT_SECRET")), Origin: strings.TrimSuffix(os.Getenv("YISURKIT_ORIGIN"), "/")}
	v, err := platform.OfflineBackup(ctx, cfg, os.Args[2], os.Args[3], os.Args[1] == "drill")
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		if v.Reason != "" {
			fmt.Fprintln(os.Stderr, "任务", v.ID, "失败阶段", v.Reason)
		}
		os.Exit(1)
	}
	fmt.Printf("校验通过，%d 张表，%d 条记录，%d 个业务文件\n", v.Tables, v.Records, v.Files)
	if v.Kind == "drill" {
		fmt.Println("隔离演练已完成，任务编号", v.ID)
	}
}
