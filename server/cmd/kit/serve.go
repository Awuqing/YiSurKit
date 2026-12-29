package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/app"
	"github.com/Awuqing/YiSurKit/server/pkg/infra"
	"github.com/Awuqing/YiSurKit/server/pkg/notify"
	"github.com/Awuqing/YiSurKit/server/pkg/platform"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func env(key string) string { return os.Getenv("YISURKIT_" + key) }

func services(ctx context.Context, data string, local bool) (platform.Config, error) {
	cfg := platform.Config{Local: local, AdminPhone: env("ADMIN_PHONE")}
	opts, err := infra.FromEnv("YISURKIT_", data)
	if err != nil {
		return cfg, err
	}
	if opts.Database.Driver != storage.SQLite {
		return cfg, errors.New("系统模块需要独立的 SQLite 文件，业务数据库请通过 storage.Options 单独连接")
	}
	cfg.Database = opts.Database.DSN
	if local {
		if opts.Cache.Addr != "" || opts.Files.Driver != "local" {
			return cfg, errors.New("本地模式不连接外部缓存或文件服务")
		}
		if cfg.AdminPhone == "" {
			cfg.AdminPhone = "19900000001"
		}
	} else {
		cfg.Secret = []byte(env("SECRET"))
		if !strings.HasPrefix(env("SMS_URL"), "https://") || env("SMS_TOKEN") == "" {
			return cfg, errors.New("短信网关需要 HTTPS 地址和令牌")
		}
		cfg.Senders = map[string]notify.Sender{"sms": notify.Gateway{URL: env("SMS_URL"), Token: env("SMS_TOKEN")}}
	}
	if v := strings.TrimSpace(env("INSPECT_TABLES")); v != "" {
		for _, name := range strings.Split(v, ",") {
			cfg.InspectTables = append(cfg.InspectTables, strings.TrimSpace(name))
		}
	}
	cfg.FileDriver = opts.Files.Driver
	if cfg.Files, err = opts.Files.Open(); err != nil {
		return cfg, err
	}
	cfg.Cache, err = opts.Cache.Open(ctx)
	return cfg, err
}
func serve(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	local := flags.Bool("local", false, "仅本机联调，使用本地验证码并禁用外部服务")
	addr := flags.String("addr", "127.0.0.1:9088", "监听地址")
	dir := flags.String("data", "", "独立数据目录")
	web := flags.String("web", env("WEB_DIR"), "可选的 Web 构建目录")
	max := flags.Int("max-inflight", 256, "同时在途请求数，0 不限制")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *dir == "" || flags.NArg() != 0 || *max < 0 {
		return errors.New("请检查 -data 目录及并发限制")
	}
	host, _, err := net.SplitHostPort(*addr)
	if err != nil || *local && !net.ParseIP(host).IsLoopback() {
		return errors.New("请指定监听地址，本地模式仅允许回环 IP")
	}
	entry := app.Endpoint{Name: "system", Address: *addr, Probes: true, MaxInflight: *max}
	scheme := "http"
	if !*local {
		pair, e := tls.LoadX509KeyPair(env("TLS_CERT"), env("TLS_KEY"))
		if e != nil {
			return errors.New("请检查 YISURKIT_TLS_CERT 和 YISURKIT_TLS_KEY")
		}
		entry.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}}
		scheme = "https"
	}
	cfg, err := services(ctx, *dir, *local)
	if err != nil {
		return err
	}
	srv, err := platform.Open(ctx, cfg)
	if err != nil {
		_ = cfg.Cache.Close()
		return err
	}
	defer srv.Close()
	entry.Handler = srv
	if *web != "" {
		if entry.Handler, err = srv.WithWeb(*web); err != nil {
			return err
		}
	}
	runtime := app.New()
	runtime.HTTP(entry)
	runtime.Worker(srv.RunWorker)
	runtime.Check(srv.Ready)
	if err = runtime.Start(ctx); err != nil {
		return err
	}
	fmt.Printf("YiSurKit %s://%s\n", scheme, runtime.Address("system"))
	return runtime.Wait()
}
