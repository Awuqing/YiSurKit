// Command kit 启动独立系统后台，或将所需的源代码导出到新目录。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
)

const usage = "kit serve | modules | plugin | export  各子命令可用 -h 查看参数"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:])
	stop()
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "plugin":
			return newPlugin(args[1:])
		case "modules":
			return listModules(args[1:])
		case "export":
			return exportProject(args[1:])
		case "serve":
			return serve(ctx, args[1:])
		case "-h", "--help", "help":
			fmt.Println(usage)
			return nil
		}
	}
	return errors.New(usage)
}
