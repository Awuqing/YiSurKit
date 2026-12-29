// 只需要 Go 标准库。可直接将 Handler 换成现有的 http.Handler。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/Awuqing/YiSurKit/server/pkg/app"
	"github.com/Awuqing/YiSurKit/server/pkg/httpkit"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "监听地址")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	router := httpkit.New(nil)
	router.Handle("GET", "/v1/hello/{name}", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"hello": r.PathValue("name"), "requestId": app.RequestID(r.Context())})
	}))
	run := app.New()
	run.HTTP(app.Endpoint{Name: "api", Address: *addr, Probes: true, Handler: router})
	if err := run.Run(ctx); err != nil {
		log.Fatal(err)
	}
}
