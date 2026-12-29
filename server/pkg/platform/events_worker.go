package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/events"
	"github.com/Awuqing/YiSurKit/server/pkg/monitor"
	"github.com/Awuqing/YiSurKit/server/pkg/outbox"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func consumeEvents(ctx context.Context, s *Server) {
	x := s.events()
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.stopped || x.done != nil {
		return
	}
	run, stop := context.WithCancel(ctx)
	x.cancel = stop
	x.done = make(chan struct{})
	go func() {
		defer func() {
			x.mu.Lock()
			close(x.done)
			x.done = nil
			x.cancel = nil
			x.mu.Unlock()
			stop()
		}()
		_ = x.queue.Run(run, s.deliverEvent)
	}()
}
func stopEvents(s *Server) {
	x := s.events()
	x.mu.Lock()
	x.stopped = true
	if x.cancel != nil {
		x.cancel()
	}
	done := x.done
	x.mu.Unlock()
	if done != nil {
		<-done
	}
}

var listenerPanic = errors.New("事件处理器异常")

func invokeListener(fn func() error) (err error) {
	defer func() {
		if recover() != nil {
			err = listenerPanic
		}
	}()
	return fn()
}

func (s *Server) deliverEvent(ctx context.Context, msg outbox.Message) (err error) {
	var e events.Event
	if err = json.Unmarshal(msg.Payload, &e); err != nil {
		return err
	}
	var consumer, outcome, parent string
	var rev int64
	err = s.db.QueryRowContext(ctx, `SELECT d.consumer,d.subscription_revision,d.outcome,coalesce(o.traceparent,'') FROM kit_event_deliveries d
 LEFT JOIN kit_event_origins o ON o.event_id=d.event_id WHERE d.id=? AND d.event_id=?`, msg.Key, e.ID).Scan(&consumer, &rev, &outcome, &parent)
	if err != nil || outcome != "" {
		return err
	}
	start := time.Now()
	ctx, finish := s.observeWork(ctx, parent, "events."+e.Name)
	defer func() { finish(err == nil) }()
	kind, target, _ := strings.Cut(consumer, "/")
	x := s.events()
	listener := x.listeners[e.Name][target]
	entry := p.EventAttempt{Result: "sent"}
	switch kind {
	case "webhook":
		var active bool
		if err = s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM kit_webhooks WHERE event_name=? AND receiver=? AND enabled=1 AND revision=?)", e.Name, target, rev).Scan(&active); err != nil {
			return err
		}
		if !active {
			entry.Result = "skipped"
		} else if sink, ok := x.targets[target]; ok {
			child, done := monitor.Child(ctx, "events.webhook."+target, "client")
			entry.Status, err = sink.Send(child, e)
			done(err == nil)
		} else {
			err = events.ErrInvalid
		}
	case "plugin":
		switch {
		case listener.ConsumeTx != nil:
			err = s.recordAttempt(ctx, msg.Key, start, entry, func(tx *sql.Tx, entry *p.EventAttempt) error {
				return invokeListener(func() error { return listener.ConsumeTx(ctx, tx, e) })
			})
			if err == nil {
				return nil
			}
		case listener.Deliver != nil:
			err = invokeListener(func() error { return listener.Deliver(ctx, e) })
		default:
			err = events.ErrInvalid
		}
	case "job":
		err = s.recordAttempt(ctx, msg.Key, start, entry, func(tx *sql.Tx, v *p.EventAttempt) error {
			return s.fireJob(ctx, tx, e, msg.Key, target, rev, v)
		})
		if err == nil {
			s.Wake()
			return nil
		}
	default:
		err = events.ErrInvalid
	}
	// 仅存固定错误类型和 HTTP 状态，不保存插件错误文本、响应正文或异常堆栈。
	switch {
	case errors.Is(err, listenerPanic):
		entry.Result = "panic"
	case errors.Is(err, events.ErrInvalid):
		entry.Result = "unavailable"
	case errors.Is(err, events.ErrRejected):
		entry.Result = "rejected"
	case err != nil:
		entry.Result = "failed"
	}
	if saveErr := s.recordAttempt(ctx, msg.Key, start, entry, nil); saveErr != nil {
		return saveErr
	}
	return err
}
func eventHistory(c *request, in p.EventSearch) (out p.EventRecords, err error) {
	const state = "COALESCE(NULLIF(d.outcome,''),o.state,'recorded')"
	q := `SELECT coalesce(d.id,e.id) AS delivery_id,e.id,e.event_name,e.event_version,e.request_id,e.resource_id,coalesce(d.consumer,'') AS consumer,` + state + ` AS state_value,
 coalesce(d.attempts,0) AS attempts,coalesce(d.status_code,0) AS status_code,e.created_at,coalesce(d.last_at,0) AS last_at,
 coalesce(src.source_id,'') AS source_id,coalesce(src.traceparent,'') AS parent_trace,coalesce(d.subscription_revision,0) AS revision,
 CASE WHEN o.state='pending' AND d.outcome='' THEN o.ready_at ELSE 0 END AS next_ms
 FROM kit_events e LEFT JOIN kit_event_origins src ON src.event_id=e.id LEFT JOIN kit_event_deliveries d ON d.event_id=e.id
 LEFT JOIN kit_outbox o ON o.topic=? AND o.event_key=d.id WHERE 1=1`
	args := []any{eventTopic}
	for _, f := range []struct{ k, v string }{{"e.id", in.EventID}, {"e.resource_id", in.Resource}, {"d.consumer", in.Consumer}, {"src.source_id", in.Source}} {
		if f.v != "" {
			q += " AND " + f.k + "=?"
			args = append(args, f.v)
		}
	}
	if in.Event != "" {
		q += " AND e.event_name=?"
		args = append(args, in.Event)
	}
	if in.State != "" {
		q += " AND " + state + "=?"
		args = append(args, in.State)
	}
	if in.RequestID != "" {
		q += " AND e.request_id=?"
		args = append(args, in.RequestID)
	}
	out.Items, out.Total, err = page(c, in.Page, q+" ORDER BY e.created_at DESC,e.id,d.id", args, func(r scanner) (v p.EventRecord, e error) {
		e = r.Scan(&v.ID, &v.EventID, &v.Event, &v.Version, &v.RequestID, &v.Resource, &v.Consumer, &v.State, &v.Attempts, &v.Status, &v.CreatedAt, &v.LastAt, &v.Source, &v.TraceID, &v.Revision, &v.ReadyAt)
		if len(v.TraceID) == 55 {
			v.TraceID = v.TraceID[3:35]
		} else {
			v.TraceID = ""
		}
		if v.ReadyAt > 0 {
			v.ReadyAt = (v.ReadyAt + 999) / 1000
		}
		return
	})
	return
}
func retryEvent(c *request, _ p.Empty) (p.Empty, error) {
	if err := c.confirmedLogin(); err != nil {
		return p.Empty{}, err
	}
	id := c.path("id")
	return mutate(c, nil, id, func(tx *sql.Tx) (p.Empty, error) {
		err := c.s.events().queue.Retry(c.ctx(), tx, id)
		if errors.Is(err, outbox.ErrNotPending) {
			err = conflict
		}
		if err == nil {
			entry := p.EventAttempt{Result: "retry", CreatedAt: c.now()}
			if err = tx.QueryRowContext(c.ctx(), "SELECT attempts FROM kit_event_deliveries WHERE id=?", id).Scan(&entry.Number); err == nil {
				err = insertEventAttempt(c.ctx(), tx, id, entry)
			}
		}
		return p.Empty{}, err
	})
}
