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

	"github.com/Awuqing/YiSurKit/server/internal/assembly"
	"github.com/Awuqing/YiSurKit/server/pkg/app"
	"github.com/Awuqing/YiSurKit/server/pkg/codegen"
	"github.com/Awuqing/YiSurKit/server/pkg/infra"
	"github.com/Awuqing/YiSurKit/server/pkg/notify"
	"github.com/Awuqing/YiSurKit/server/pkg/platform"
)

// 由本机生成器输出的独立注册文件在启动前填充。
var generatedExtensions []platform.Extension

func env(key string) string { return os.Getenv("YISURKIT_" + key) }

func services(ctx context.Context, data string, local bool) (platform.Config, error) {
	return configure(ctx, data, local, assembly.Default())
}
func configure(ctx context.Context, data string, local bool, profile string) (platform.Config, error) {
	cfg := platform.Config{Environment: env("ENVIRONMENT"), Plugins: assembly.Plugins, SourceProviders: assembly.SourceProviders, DataDir: data, Origin: strings.TrimSuffix(env("ORIGIN"), "/"), Local: local, Extensions: generatedExtensions, AdminPhone: env("ADMIN_PHONE")}
	if v := env("API_ORIGINS"); v != "" {
		cfg.APIOrigins = strings.Split(v, ",")
	}
	opts, err := infra.FromEnv("YISURKIT_", data)
	if err != nil {
		return cfg, err
	}
	cfg.ModuleAccess, err = moduleAccess()
	if err != nil {
		return cfg, err
	}
	cfg.Modules, _, err = platform.ModulePlanFor(profile, cfg.Plugins, cfg.ModuleAccess)
	if err != nil {
		return cfg, err
	}
	cfg.DatabaseOptions = opts.Database
	cfg.RequireEmptyDatabase, err = infra.RequireEmptyDatabase("YISURKIT_", opts.Database.Driver)
	if err != nil {
		return cfg, err
	}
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
		if addr := env("SMTP_ADDR"); addr != "" {
			if _, _, e := net.SplitHostPort(addr); e != nil || env("SMTP_FROM") == "" || (env("SMTP_USERNAME") == "") != (env("SMTP_PASSWORD") == "") {
				return cfg, errors.New("请核对 SMTP 地址、发件人和凭据")
			}
			cfg.Senders["email"] = notify.Mail{Address: addr, From: env("SMTP_FROM"), Username: env("SMTP_USERNAME"), Password: env("SMTP_PASSWORD")}
		}
		for _, id := range []string{"webhook", "push", "sms_backup", "email_backup"} {
			key := strings.ToUpper(id)
			if env(key+"_URL") != "" {
				if !strings.HasPrefix(env(key+"_URL"), "https://") || env(key+"_TOKEN") == "" {
					return cfg, errors.New("通知渠道需要 HTTPS 地址和令牌")
				}
				cfg.Senders[id] = notify.Gateway{URL: env(key + "_URL"), Token: env(key + "_TOKEN")}
			}
		}
	}
	cfg.InspectTables, err = codegen.ParseInspectTables(env("INSPECT_TABLES"))
	if err != nil {
		return cfg, err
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
	local := flags.Bool("local", false, "仅本机联调，使用本地验证码、文件和缓存")
	profile := flags.String("modules", assembly.Default(), profileHelp)
	mode := flags.String("mode", env("MODE"), "single 单系统（默认）或 platform 多租户平台")
	addr := flags.String("addr", "127.0.0.1:9088", "监听地址")
	dir := flags.String("data", "", "独立数据目录")
	project := flags.String("project", "", "本机开发项目根目录，允许初始管理员接入代码和保存启动模块")
	web := flags.String("web", env("WEB_DIR"), "可选的 Web 构建目录")
	streams := flags.Int("max-streams", 1024, "实时订阅独立连接上限，0 与普通请求共用")
	max := flags.Int("max-inflight", 256, "同时在途请求数，0 不限制")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *dir == "" || flags.NArg() != 0 || *max < 0 || *streams < 0 {
		return errors.New("请检查 -data 目录及并发限制")
	}
	host, _, err := net.SplitHostPort(*addr)
	if err != nil || *local && !net.ParseIP(host).IsLoopback() {
		return errors.New("请指定监听地址，本地模式仅允许回环 IP")
	}
	var workspace *codegen.Project
	if *project != "" {
		if !*local {
			return errors.New("-project 仅可与 -local 一起使用")
		}
		workspace, err = codegen.OpenProject(*project)
		if err != nil {
			return err
		}
	}
	entry := app.Endpoint{Name: "system", Address: *addr, Probes: true, MaxInflight: *max, MaxStreams: *streams, IsStream: platform.IsStream}
	scheme := "http"
	if !*local {
		pair, e := tls.LoadX509KeyPair(env("TLS_CERT"), env("TLS_KEY"))
		if e != nil {
			return errors.New("请检查 YISURKIT_TLS_CERT 和 YISURKIT_TLS_KEY")
		}
		entry.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}}
		scheme = "https"
	}
	cfg, err := configure(ctx, *dir, *local, *profile)
	if err != nil {
		return err
	}
	if cfg.Origin == "" && *local && !strings.HasSuffix(*addr, ":0") {
		cfg.Origin = scheme + "://" + *addr
	}
	cfg.Mode = platform.Mode(*mode)
	cfg.Project = workspace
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
