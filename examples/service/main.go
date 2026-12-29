// 使用同一份代码分别启动后端实例和可选的前置服务。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/app"
	"github.com/Awuqing/YiSurKit/server/pkg/cluster"
)

type service struct {
	name, addr, upstream string
	client               *cluster.Client
}

func (s *service) Name() string { return s.name }
func (s *service) Init(_ context.Context, a *app.App) error {
	if s.upstream != "" {
		c, err := cluster.New(cluster.Options{Discovery: cluster.Static(strings.Split(s.upstream, ",")...), Timeout: 2 * time.Second, MaxInFlight: 64})
		if err != nil {
			return err
		}
		s.client = c
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", s.status)
	a.HTTP(app.Endpoint{Name: s.name, Address: s.addr, Probes: true, Handler: mux, MaxInflight: 128})
	return nil
}
func (s *service) Stop(context.Context) error {
	if s.client != nil {
		return s.client.Close()
	}
	return nil
}
func (s *service) status(w http.ResponseWriter, r *http.Request) {
	if s.client == nil {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"instance": s.name, "requestId": app.RequestID(r.Context())})
		return
	}
	req, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, "/v1/status", nil)
	res, err := s.client.Do(req)
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, cluster.ErrBusy) || errors.Is(err, cluster.ErrUnavailable) {
			status = http.StatusServiceUnavailable
		}
		http.Error(w, "upstream unavailable", status)
		return
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		http.Error(w, "upstream failed", 502)
		return
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 4097))
	if err != nil || len(data) > 4096 || !json.Valid(data) {
		http.Error(w, "invalid upstream response", 502)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}
func main() {
	var s service
	flag.StringVar(&s.name, "name", "api", "实例名称")
	flag.StringVar(&s.addr, "addr", "127.0.0.1:8080", "监听地址")
	flag.StringVar(&s.upstream, "upstream", "", "上游地址，用逗号分隔")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	a := app.New()
	a.Use(&s)
	if err := a.Run(ctx); err != nil {
		log.Fatal(err)
	}
}
