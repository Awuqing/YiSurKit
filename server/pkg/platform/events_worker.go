package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/Awuqing/YiSurKit/server/pkg/events"
	"github.com/Awuqing/YiSurKit/server/pkg/outbox"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"strings"
)

func consumeEvents(ctx context.Context, s *Server) {
	x := s.events()
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.stopped || x.done != nil || len(x.targets) == 0 && len(x.listeners) == 0 {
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
func (s *Server) deliverEvent(ctx context.Context, msg outbox.Message) error {
	var e events.Event
	if err := json.Unmarshal(msg.Payload, &e); err != nil {
		return err
	}
	var consumer, outcome string
	var rev int64
	err := s.db.QueryRowContext(ctx, "SELECT consumer,subscription_revision,outcome FROM kit_event_deliveries WHERE id=? AND event_id=?", msg.Key, e.ID).Scan(&consumer, &rev, &outcome)
	if err != nil || outcome != "" {
		return err
	}
	kind, target, _ := strings.Cut(consumer, "/")
	x := s.events()
	status := 0
	if kind == "webhook" {
		var current bool
		if err = s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM kit_webhooks WHERE event_name=? AND receiver=? AND enabled=1 AND revision=?)", e.Name, target, rev).Scan(&current); err != nil {
			return err
		}
		if !current {
			outcome = "skipped"
		} else if sink, ok := x.targets[target]; ok {
			status, err = sink.Send(ctx, e)
		} else {
			err = events.ErrInvalid
		}
	} else if fn := x.listeners[e.Name][target].Deliver; kind == "plugin" && fn != nil {
		err = fn(ctx, e)
	} else {
		err = events.ErrInvalid
	}
	if err == nil && outcome == "" {
		outcome = "sent"
	}
	if _, saveErr := s.db.ExecContext(ctx, "UPDATE kit_event_deliveries SET last_at=?,attempts=attempts+1,status_code=?,outcome=? WHERE id=? AND outcome=''", s.now(), status, outcome, msg.Key); saveErr != nil {
		return saveErr
	}
	return err
}
func eventHistory(c *request, in p.EventSearch) (out p.EventRecords, err error) {
	const state = "COALESCE(NULLIF(d.outcome,''),o.state,'recorded')"
	q := `SELECT coalesce(d.id,e.id) AS delivery_id,e.id,e.event_name,e.event_version,e.request_id,e.resource_id,coalesce(d.consumer,'') AS consumer,` + state + ` AS state_value,
 coalesce(d.attempts,0) AS attempts,coalesce(d.status_code,0) AS status_code,e.created_at,coalesce(d.last_at,0) AS last_at
 FROM kit_events e LEFT JOIN kit_event_deliveries d ON d.event_id=e.id
 LEFT JOIN kit_outbox o ON o.topic=? AND o.event_key=d.id WHERE 1=1`
	args := []any{eventTopic}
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
		e = r.Scan(&v.ID, &v.EventID, &v.Event, &v.Version, &v.RequestID, &v.Resource, &v.Consumer, &v.State, &v.Attempts, &v.Status, &v.CreatedAt, &v.LastAt)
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
		return p.Empty{}, err
	})
}
