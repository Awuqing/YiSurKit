package platform

import (
	"bufio"
	"context"
	"encoding/json"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/gorilla/websocket"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestInboxLive(t *testing.T) {
	f := start(t)
	user := moduleLogin(t, f.url, "19900000078")
	deadline, cancel := context.WithTimeout(ctx, 9*time.Second)
	defer cancel()
	req := must(http.NewRequestWithContext(deadline, "GET", f.url+"/v1/events", nil))
	resp := must(user.client.Do(req))
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode)
	}
	stream := bufio.NewScanner(resp.Body)
	read := func() int {
		for stream.Scan() {
			if line := stream.Text(); strings.HasPrefix(line, "data: ") {
				var msg p.NoticeCount
				if err := json.Unmarshal([]byte(line[6:]), &msg); err != nil {
					t.Fatal(err)
				}
				return msg.Unread
			}
		}
		t.Fatal("推送提前结束", stream.Err())
		return -1
	}
	initial := read()
	headers := http.Header{"Origin": []string{f.url}}
	for _, cookie := range user.client.Jar.Cookies(must(url.Parse(f.url + "/v1/ws"))) {
		headers.Add("Cookie", cookie.String())
	}
	conn, _, err := websocket.DefaultDialer.DialContext(deadline, "ws"+strings.TrimPrefix(f.url, "http")+"/v1/ws", headers)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(8 * time.Second))
	var msg p.NoticeCount
	if err = conn.ReadJSON(&msg); err != nil || msg.Unread != initial {
		t.Fatal("初始快照不一致", err)
	}
	var v p.Ticket
	user.call(t, "POST", "/v1/tickets", encoded(p.OpenTicket{Subject: "消息测试", Category: "示例", Body: "内容"}), 200, &v)
	reply := p.TicketAction{Action: "reply", Revision: v.Revision, Body: "已收到"}
	must(f.admin.UpdateTicket(ctx, v.ID, reply))
	if read() != initial+1 {
		t.Fatal("SSE 未读数未刷新")
	}
	if err = conn.ReadJSON(&msg); err != nil || msg.Unread != initial+1 {
		t.Fatal("WebSocket 未读数未刷新", err)
	}
	// 已打开的连接在退出后也要停止推送。
	user.call(t, "DELETE", "/v1/session", "", 200, nil)
	reply.Revision++
	must(f.admin.UpdateTicket(ctx, v.ID, reply))
	if err = conn.ReadJSON(&msg); err == nil {
		t.Fatal("退出后仍在推送")
	}
	for stream.Scan() {
		if strings.HasPrefix(stream.Text(), "data:") {
			t.Fatal("退出后仍在推送")
		}
	}
	if deadline.Err() != nil {
		t.Fatal("未及时断开失效订阅")
	}
}
