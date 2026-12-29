// 从 YiSurKit/server 运行 go run ../examples/cluster/main.go。
// 示例只在回环随机端口启动前端和两个后端，四次请求验证结束后自动关停。
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/app"
	"github.com/Awuqing/YiSurKit/server/pkg/cluster"
)

const trace = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	backends := app.New()
	for _, name := range []string{"A", "B"} {
		// 仅演示可信服务间流量。实际部署还应限制访问来源并验证服务身份。
		backends.HTTP(app.Endpoint{
			Name: name, Address: "127.0.0.1:0", TrustRequestID: true,
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				h := cluster.Headers(r.Context())
				if r.URL.Path != "/items" || r.Header.Get("Cookie") != "" || h.Get("traceparent") != trace {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				_, _ = io.WriteString(w, name)
			}),
		})
	}
	if err := backends.Start(ctx); err != nil {
		return err
	}
	defer backends.Close()

	catalog, err := cluster.New(cluster.Options{
		Discovery: cluster.Static("http://"+backends.Address("A"), "http://"+backends.Address("B")),
		Timeout:   2 * time.Second,
	})
	if err != nil {
		return err
	}
	defer catalog.Close()

	front := app.New()
	front.HTTP(app.Endpoint{
		Name: "front", Address: "127.0.0.1:0",
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			out, err := http.NewRequestWithContext(r.Context(), http.MethodGet, "/items", nil)
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			res, err := catalog.Do(out)
			if err != nil {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			defer res.Body.Close()
			if res.StatusCode != http.StatusOK || res.Header.Get("X-Request-ID") != app.RequestID(r.Context()) {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			_, _ = io.Copy(w, io.LimitReader(res.Body, 16))
		}),
	})
	if err := front.Start(ctx); err != nil {
		return err
	}
	defer front.Close()

	browser := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{}}
	defer browser.CloseIdleConnections()
	for _, want := range []string{"A", "B", "A", "B"} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+front.Address("front")+"/", nil)
		if err != nil {
			return err
		}
		req.Header.Set("X-Request-ID", "untrusted")
		req.Header.Set("traceparent", trace)
		req.Header.Set("Cookie", "example=local")
		res, err := browser.Do(req)
		if err != nil {
			return err
		}
		body, err := io.ReadAll(io.LimitReader(res.Body, 16))
		res.Body.Close()
		id := res.Header.Get("X-Request-ID")
		if err != nil || res.StatusCode != 200 || string(body) != want || id == "" || id == "untrusted" {
			return errors.New("轮询或请求跟踪验证失败")
		}
		fmt.Printf("实例 %s，请求号与链路标记一致\n", body)
	}
	stats := catalog.Stats()
	fmt.Printf("共调用 %d 次，失败 %d 次\n", stats.Requests, stats.Failures)
	return nil
}
