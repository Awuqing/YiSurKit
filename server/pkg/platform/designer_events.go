package platform

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

type designFeed struct {
	mu      sync.Mutex
	clients map[*designWatch]bool
	stopped chan struct{}
}
type designWatch struct {
	user    string
	depends map[string]bool
	change  chan struct{}
}

func registerDesignFeed(s *Server) {
	if !s.streamEndpoint() {
		return
	}
	hub := &designFeed{clients: map[*designWatch]bool{}, stopped: make(chan struct{})}
	s.modules["designer.events"] = hub
	s.mountNative("DesignerEvents", s.designerEvents)
	s.stoppers = append(s.stoppers, func(*Server) { close(hub.stopped) })
}
func (s *Server) signalDesign(key string) {
	hub, _ := s.modules["designer.events"].(*designFeed)
	if hub == nil {
		return
	}
	hub.mu.Lock()
	defer hub.mu.Unlock()
	// 只有事务提交成功才触发，不传递来源记录、操作者或变更值。
	for watch := range hub.clients {
		if watch.depends == nil || watch.depends[key] {
			select {
			case watch.change <- struct{}{}:
			default:
			}
		}
	}
}
func (h *designFeed) register(w *designWatch) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.clients) >= 512 {
		return false
	}
	count := 0
	for other := range h.clients {
		if other.user == w.user {
			count++
		}
	}
	if count >= 6 {
		return false
	}
	h.clients[w] = true
	return true
}
func (h *designFeed) unregister(w *designWatch) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.clients, w)
}

// 仅按当前用户有权读取的表单范围计数，既不读取表单密文，也不向浏览器暴露计数。
// 服务实例内提交可立即触发。分布式部署和其他数据源仍由客户端定时刷新兜底。
func (c *request) designSnapshot(reports []string) (map[string]bool, string, error) {
	keys := map[string]bool{}
	versions := map[string]int64{}
	for _, key := range reports {
		doc, e := readDesign(c.ctx(), c.s.db, key)
		if e != nil || !c.canViewDesign(doc) || doc.live.Kind != "report" {
			return nil, "", denied
		}
		keys[key] = true
		versions[key] = doc.live.Version
		for _, panel := range doc.live.Charts {
			form, found := strings.CutPrefix(panel.Source, "form:")
			if !found || keys[form] {
				continue
			}
			if len(keys) > 32 {
				return nil, "", limited
			}
			keys[form] = true
			source, e := readDesign(c.ctx(), c.s.db, form)
			if e != nil || source.live.Kind != "form" || !c.canViewDesign(source) {
				continue
			}
			parts, args := c.designEntryScope(source)
			var n int64
			if e = c.s.db.QueryRowContext(c.ctx(), "SELECT COUNT(*)"+parts, args...).Scan(&n); e != nil {
				return nil, "", e
			}
			versions[form] = source.live.Version
			versions[form+".count"] = n
		}
	}
	return keys, encoded(versions), nil
}

func (s *Server) designerEvents(w http.ResponseWriter, r *http.Request) {
	c := s.newRequest(w, r, nativeRoutes["DesignerEvents"].op)
	if e := c.authorize(); e != nil {
		writeProblem(w, c.id, e)
		return
	}
	raw := r.URL.Query().Get("reports")
	if len(raw) > 6*41 {
		writeProblem(w, c.id, bad("reports"))
		return
	}
	reports := strings.Split(raw, ",")
	if len(reports) > 6 {
		writeProblem(w, c.id, bad("reports"))
		return
	}
	for i, key := range reports {
		if !validKey(key) || slices.Contains(reports[:i], key) {
			writeProblem(w, c.id, bad("reports"))
			return
		}
	}
	hub := s.modules["designer.events"].(*designFeed)
	sub := &designWatch{user: c.session.User.ID, change: make(chan struct{}, 1)}
	if !hub.register(sub) {
		writeProblem(w, c.id, limited)
		return
	}
	defer hub.unregister(sub)
	snapshot := func() (string, error) {
		keys, sig, e := c.designSnapshot(reports)
		if e != nil {
			return "", e
		}
		hub.mu.Lock()
		sub.depends = keys
		hub.mu.Unlock()
		return sig, nil
	}
	previous, e := snapshot()
	if e != nil {
		writeProblem(w, c.id, e)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	end := s.TrackConnection("sse", r.Header.Get("Last-Event-ID") != "")
	reason := "error"
	defer func() { end(reason) }()
	ctl := http.NewResponseController(w)
	send := func(data string) bool {
		_ = ctl.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if _, e := fmt.Fprint(w, data+"\n\n"); e != nil {
			return false
		}
		return ctl.Flush() == nil
	}
	if !send("data: ready\nid: " + c.id) {
		return
	}
	tick := time.NewTicker(12 * time.Second)
	defer tick.Stop()
	for {
		changed := false
		select {
		case <-r.Context().Done():
			reason = "client"
			return
		case <-hub.stopped:
			reason = "complete"
			return
		case <-sub.change:
			// 将成批到达的通知合并为一次范围核验。
			select {
			case <-r.Context().Done():
				reason = "client"
				return
			case <-hub.stopped:
				reason = "complete"
				return
			case <-time.After(250 * time.Millisecond):
			}
			changed = true
		case <-tick.C:
		}
		if c.authenticate(s.db) != nil || !c.streamAllowed() {
			reason = "complete"
			return
		}
		if !changed {
			if !send(": keep-alive") {
				return
			}
			continue
		}
		next, e := snapshot()
		if e != nil {
			reason = "complete"
			return
		}
		if next != previous {
			if !send("data: refresh") {
				return
			}
			previous = next
		}
	}
}
