// 从 server 执行 go run ../examples/telemetry/main.go。
// 网关与库存服务在两个进程中运行。只监听随机回环端口，完成一次请求和两次指标拉取后退出。
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/app"
	"github.com/Awuqing/YiSurKit/server/pkg/cluster"
	"github.com/Awuqing/YiSurKit/server/pkg/telemetry"
)

type event struct {
	Trace   string `json:"trace_id"`
	Span    string `json:"span_id"`
	Parent  string `json:"parent_span_id"`
	Request string `json:"request_ref"`
}

func start(ctx context.Context, name, pattern, label string, logOutput io.Writer, h http.HandlerFunc) (*app.App, error) {
	stats := telemetry.New(slog.New(slog.NewJSONHandler(logOutput, nil)))
	mux := http.NewServeMux()
	mux.HandleFunc(pattern, h)
	a := app.New()
	a.HTTP(app.Endpoint{
		Name: name, Address: "127.0.0.1:0", Handler: mux, MaxInflight: 32,
		Observer: stats.Observer(map[string]string{pattern: label}),
		// 示例中的库存端口只接收本机网关请求。实际部署还应验证上游服务身份。
		TrustRequestID: name == "stock",
	})
	// 指标端口不安装观测器，不对外暴露，也不把拉取本身计入业务流量。
	a.HTTP(app.Endpoint{Name: "metrics", Address: "127.0.0.1:0", Handler: stats})
	return a, a.Start(ctx)
}

func backend(ctx context.Context) error {
	a, err := start(ctx, "stock", "GET /stock/{id}", "stock.read", os.Stdout, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	if err != nil {
		return err
	}
	fmt.Println(a.Address("stock"), a.Address("metrics"))
	_, _ = io.Copy(io.Discard, os.Stdin)
	return a.Close()
}

func scrape(client *http.Client, addr, route string) error {
	res, err := client.Get("http://" + addr + "/metrics")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if err != nil || res.StatusCode != 200 || !bytes.Contains(body, []byte(`route="`+route+`",status="204"} 1`)) {
		return errors.New("指标核验失败")
	}
	return nil
}

func gateway(ctx context.Context) (err error) {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	child := exec.CommandContext(ctx, exe, "--backend")
	child.Env = []string{"TMPDIR=" + os.TempDir()}
	child.Stderr = os.Stderr
	in, err := child.StdinPipe()
	if err != nil {
		return err
	}
	out, err := child.StdoutPipe()
	if err != nil {
		return err
	}
	if err = child.Start(); err != nil {
		return err
	}
	lines := bufio.NewReader(out)
	defer func() {
		_ = in.Close()
		_, _ = io.Copy(io.Discard, lines)
		err = errors.Join(err, child.Wait())
	}()
	first, err := lines.ReadString('\n')
	ports := strings.Fields(first)
	if err != nil || len(ports) != 2 || !strings.HasPrefix(ports[0], "127.0.0.1:") || !strings.HasPrefix(ports[1], "127.0.0.1:") {
		return errors.New("库存服务启动失败")
	}
	stock, err := cluster.New(cluster.Options{Discovery: cluster.Static("http://" + ports[0]), Timeout: 2 * time.Second})
	if err != nil {
		return err
	}
	defer stock.Close()

	var records bytes.Buffer
	front, err := start(ctx, "gateway", "GET /products/{id}", "products.read", &records, func(w http.ResponseWriter, r *http.Request) {
		// 使用原上下文创建内部请求，cluster 只传播已筛选的跟踪字段。
		req, err := http.NewRequestWithContext(r.Context(), "GET", "/stock/"+url.PathEscape(r.PathValue("id")), nil)
		if err != nil {
			w.WriteHeader(500)
			return
		}
		res, err := stock.Do(req)
		if err != nil {
			w.WriteHeader(502)
			return
		}
		defer res.Body.Close()
		w.WriteHeader(res.StatusCode)
	})
	if err != nil {
		return err
	}
	defer front.Close()
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{}}
	defer client.CloseIdleConnections()
	res, err := client.Get("http://" + front.Address("gateway") + "/products/42")
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode != 204 {
		return errors.New("网关请求失败")
	}
	if err = scrape(client, front.Address("metrics"), "products.read"); err != nil {
		return err
	}
	if err = scrape(client, ports[1], "stock.read"); err != nil {
		return err
	}
	if err = front.Close(); err != nil {
		return err
	}
	var parent, downstream event
	if err = json.Unmarshal(records.Bytes(), &parent); err != nil {
		return err
	}
	if err = json.NewDecoder(lines).Decode(&downstream); err != nil {
		return err
	}
	if len(parent.Trace) != 32 || parent.Trace != downstream.Trace || parent.Parent != "" ||
		len(parent.Span) != 16 || parent.Span != downstream.Parent || parent.Span == downstream.Span ||
		len(parent.Request) != 24 || parent.Request != downstream.Request {
		return errors.New("跨进程追踪核验失败")
	}
	fmt.Println("网关与库存服务各完成一次请求，两个指标端点均记录 HTTP 204")
	fmt.Println("跨进程 trace ID 一致，父子 span 与请求号摘要匹配")
	return nil
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	run := gateway
	if len(os.Args) == 2 && os.Args[1] == "--backend" {
		run = backend
	}
	if err := run(ctx); err != nil {
		log.Fatal(err)
	}
}
