package platform

import (
	"bufio"
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func TestDesignerEventVisibility(t *testing.T) {
	f := start(t, func(cfg *Config) { cfg.Modules = []string{"designer", "gateway"} })
	form := p.DesignerDocument{Key: "reading", Title: "抄表", Kind: "form", Scope: "self", Viewers: []string{"*"}, Submitters: []string{"user"}, Fields: []p.DesignerField{{Kind: "number", Label: "数值", Key: "meter"}}}
	form = must(f.admin.DesignerSave(ctx, form.Key, p.DesignerSave{Document: form, Publish: true}))
	report := p.DesignerDocument{Key: "analysis", Title: "统计", Kind: "report", Viewers: []string{"*"}, Charts: []p.DesignerChart{{Key: "total", Kind: "metric", Title: "总计", Source: "form:reading", Aggregate: "sum", Field: "meter"}}}
	must(f.admin.DesignerSave(ctx, report.Key, p.DesignerSave{Document: report, Publish: true}))
	client := moduleLogin(t, f.url, "19900000004")
	const endpoint = "/v1/designer/events?reports="
	client.call(t, "GET", endpoint+"reading", "", 403, nil)
	client.call(t, "GET", endpoint+"analysis,analysis", "", 400, nil)
	deadline, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req := must(http.NewRequestWithContext(deadline, "GET", f.url+endpoint+report.Key, nil))
	if !IsStream(req) {
		t.Fatal("未使用独立长连接限额")
	}
	resp := must(client.client.Do(req))
	defer resp.Body.Close()
	scanner := bufio.NewScanner(resp.Body)
	if resp.StatusCode != 200 || !scanner.Scan() || scanner.Text() != "data: ready" {
		t.Fatal("报表事件连接失败", resp.StatusCode)
	}
	events := make(chan string, 4)
	go func() {
		defer close(events)
		for scanner.Scan() {
			if strings.HasPrefix(scanner.Text(), "data: ") {
				select {
				case events <- scanner.Text():
				case <-deadline.Done():
					return
				}
			}
		}
	}()
	input := p.DesignerInput{Version: form.Version, Values: []p.DesignerValue{{Key: "meter", Value: "315"}}}
	must(f.admin.DesignerSubmit(ctx, form.Key, input))
	select {
	case <-events:
		t.Fatal("个人报表收到了其他用户的变更")
	case <-time.After(600 * time.Millisecond):
	}
	client.call(t, "POST", "/v1/designer/docs/reading/entries", encoded(input), 200, nil)
	if value := <-events; value != "data: refresh" {
		t.Fatal("缺少更新信号或传递了业务数据")
	}
	client.call(t, "DELETE", "/v1/session", "", 200, nil)
	must(f.admin.DesignerSubmit(ctx, form.Key, input))
	if _, ok := <-events; ok || deadline.Err() != nil {
		t.Fatal("会话退出后未立即断开")
	}
}
