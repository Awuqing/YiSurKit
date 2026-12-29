package platform

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/gorilla/websocket"
)

// IsStream 供 app.Endpoint 单独限制长连接，普通 REST 请求继续使用自己的并发上限。
func IsStream(r *http.Request) bool {
	if r.Method != "GET" {
		return false
	}
	switch r.URL.Path {
	case "/v1/session/changes", "/v1/events", "/v1/ws", "/v1/jobs/events", "/v1/designer/events":
		return true
	}
	return false
}

// 只有独立入口能按 IsStream 识别长连接并在关机时主动取消。
// 由宿主按请求挂载的子路径使用短查询，避免维护时被仍在等待推送的请求阻塞。
func (s *Server) streamEndpoint() bool { return s.cfg.BasePath == "" && !s.embedded }

type liveHub struct {
	policyMu sync.Mutex
	mu       sync.Mutex
	ctx      context.Context
	cancel   context.CancelFunc
	server   *Server
	clients  map[string]map[chan int]struct{}
	workers  sync.WaitGroup
	pollStop context.CancelFunc
	stamp    string
	signal   chan struct{}
}

func (s *Server) setupLive() {
	ctx, cancel := context.WithCancel(context.Background())
	h := &liveHub{ctx: ctx, cancel: cancel, server: s, clients: make(map[string]map[chan int]struct{})}
	h.signal = make(chan struct{})
	s.mountNative("SessionEvents", h.connect)
	if s.cfg.active["messages"] {
		s.mountNative("InboxEvents", h.connect)
		s.mountNative("InboxSocket", h.connect)
	}
	s.stoppers = append(s.stoppers, func(*Server) {
		h.mu.Lock()
		h.cancel()
		h.mu.Unlock()
		h.workers.Wait()
	})
}
func (h *liveHub) watch(user string) (chan int, func(), error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ctx.Err() != nil || len(h.clients[user]) >= 8 || len(h.clients) >= 4096 {
		return nil, nil, fail(429, "too_many_streams", "当前订阅过多，请稍后重试")
	}
	send := make(chan int, 1)
	if h.clients[user] == nil {
		h.clients[user] = make(map[chan int]struct{})
	}
	h.clients[user][send] = struct{}{}
	if len(h.clients) == 1 && len(h.clients[user]) == 1 {
		// 每一轮有订阅者时只启动一个批量查询。最后一个订阅者离开时及时取消。
		ctx, cancel := context.WithCancel(h.ctx)
		h.pollStop = cancel
		h.workers.Add(1)
		go h.poll(ctx)
	}
	return send, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.clients[user], send)
		if len(h.clients[user]) == 0 {
			delete(h.clients, user)
		}
		if len(h.clients) == 0 {
			h.pollStop()
		}
	}, nil
}
func (h *liveHub) poll(ctx context.Context) {
	defer h.workers.Done()
	timer := time.NewTicker(2 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		h.syncPolicy(ctx)
		if !h.server.cfg.active["messages"] {
			continue
		}
		h.mu.Lock()
		ids := make([]string, 0, len(h.clients))
		for id := range h.clients {
			ids = append(ids, id)
		}
		h.mu.Unlock()
		for len(ids) > 0 {
			n := min(300, len(ids))
			h.update(ctx, ids[:n])
			ids = ids[n:]
		}
	}
}
func (h *liveHub) update(parent context.Context, ids []string) {
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	now := h.server.now()
	args := []any{now, now}
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := h.server.db.QueryContext(ctx, "SELECT user_id,count(*) FROM kit_inbox WHERE read_at=0 AND archived=0 AND "+activeInbox+" AND user_id IN (?"+strings.Repeat(",?", len(ids)-1)+") GROUP BY user_id", args...)
	if err != nil {
		return
	}
	defer rows.Close()
	totals := make(map[string]int)
	for rows.Next() {
		var id string
		var count int
		if rows.Scan(&id, &count) != nil {
			return
		}
		totals[id] = count
	}
	if rows.Err() != nil || ctx.Err() != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, id := range ids {
		for ch := range h.clients[id] {
			// 慢客户端只保留最近一次未读数快照。
			select {
			case <-ch:
			default:
			}
			ch <- totals[id]
		}
	}
}
func (h *liveHub) connect(w http.ResponseWriter, r *http.Request) {
	ws := r.URL.Path == "/v1/ws"
	name := "InboxEvents"
	onlyPolicy := r.URL.Path == "/v1/session/changes"
	if onlyPolicy {
		name = "SessionEvents"
	}
	if ws {
		name = "InboxSocket"
	}
	c := h.server.newRequest(w, r, Operation{Name: name, Method: "GET", Path: r.URL.Path, Permission: "session"})
	if r.Method != "GET" || r.URL.RawQuery != "" {
		writeProblem(w, c.id, bad("request"))
		return
	}
	if err := c.authorize(); err != nil {
		writeProblem(w, c.id, err)
		return
	}
	ch, remove, err := h.watch(c.login.UserID)
	if err != nil {
		writeProblem(w, c.id, err)
		return
	}
	defer remove()
	count := 0
	if !onlyPolicy {
		unread, e := noticeCount(c, p.Empty{})
		if e != nil {
			writeProblem(w, c.id, e)
			return
		}
		count = unread.Unread
	}
	version, signal := h.currentPolicy()
	if version == "" {
		h.syncPolicy(c.ctx())
		version, signal = h.currentPolicy()
	}
	ended := make(chan struct{})
	var write func(int) error
	if ws {
		// 浏览器来源已在 ServeHTTP 校验。这里只接受订阅，不接收业务命令。
		u := websocket.Upgrader{HandshakeTimeout: 5 * time.Second}
		inner := w
		if rec, ok := w.(*statusWriter); ok {
			inner = rec.Unwrap()
		}
		conn, err := u.Upgrade(inner, r, nil)
		if err != nil {
			return
		}
		if rec, ok := w.(*statusWriter); ok {
			rec.status = 101
		}
		defer conn.Close()
		conn.SetReadLimit(128)
		go func() { defer close(ended); _, _, _ = conn.ReadMessage() }()
		write = func(n int) error {
			if err := conn.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
				return err
			}
			return conn.WriteJSON(p.NoticeCount{Unread: n, PolicyVersion: version})
		}
	} else {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("X-Accel-Buffering", "no")
		ctl := http.NewResponseController(w)
		write = func(n int) error {
			_ = ctl.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if _, err := fmt.Fprintf(w, "data: %s\nid: %s\n\n", encoded(p.NoticeCount{Unread: n, PolicyVersion: version}), c.id); err != nil {
				return err
			}
			return ctl.Flush()
		}
	}
	kind := "sse"
	if ws {
		kind = "websocket"
	}
	end := h.server.TrackConnection(kind, r.Header.Get("Last-Event-ID") != "")
	reason := "error"
	defer func() { end(reason) }()
	if write(count) != nil {
		return
	}
	pulse := time.NewTicker(15 * time.Second)
	defer pulse.Stop()
	for {
		select {
		case <-c.ctx().Done():
			reason = "client"
			return
		case <-h.ctx.Done():
			reason = "complete"
			return
		case <-ended:
			reason = "client"
			return
		case <-signal:
			version, signal = h.currentPolicy()
		case n := <-ch:
			if onlyPolicy || n == count {
				continue
			}
			count = n
		case <-pulse.C:
		}
		// 首次快照之后，所有状态变化和心跳都必须重新验证原会话。
		if c.authenticate(h.server.db) != nil {
			reason = "complete"
			return
		}
		if err := write(count); err != nil {
			if x, ok := err.(interface{ Timeout() bool }); ok && x.Timeout() {
				reason = "timeout"
			}
			return
		}
	}
}
