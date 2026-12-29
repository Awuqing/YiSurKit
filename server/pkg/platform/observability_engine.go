package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

type alertPolicy struct {
	p.AlertRule
	actor string
}

func readAlert(ctx context.Context, tx *sql.Tx, id string) (p.AlertEvent, error) {
	return observationJSON[p.AlertEvent](tx.QueryRowContext(ctx, "SELECT payload FROM kit_obs_events WHERE id=?", id))
}
func storeAlert(ctx context.Context, tx *sql.Tx, item *p.AlertEvent) error {
	item.Revision++
	if item.Revision == 1 {
		_, err := tx.ExecContext(ctx, "INSERT INTO kit_obs_events(id,rule_key,state,fired_at,payload) VALUES(?,?,?,?,?)", item.ID, item.Rule, item.State, item.FiredAt, encoded(item))
		return err
	}
	return identity.Updated(tx.ExecContext(ctx, "UPDATE kit_obs_events SET state=?,payload=? WHERE id=?", item.State, encoded(item), item.ID))
}

func logAlert(ctx context.Context, tx *sql.Tx, id, actor, action, note string, now int64) error {
	h := p.AlertHistoryItem{Action: action, Actor: actor, Note: note, At: now}
	_, err := tx.ExecContext(ctx, "INSERT INTO kit_obs_history(id,target_id,created_at,payload) VALUES(?,?,?,?)", fmt.Sprintf("%019d.%s", time.Now().UnixNano(), identity.ID()), id, now, encoded(h))
	return err
}
func (r alertPolicy) matches(n float64) bool {
	switch r.Compare {
	case "gt":
		return n > r.Threshold
	case "gte":
		return n >= r.Threshold
	case "lt":
		return n < r.Threshold
	case "lte":
		return n <= r.Threshold
	}
	return false
}

// 通知只进入消息中心队列。发送前按当前角色复核配置人的权限，遵循接收方的订阅与免打扰设置。
func (x *observationRuntime) notify(ctx context.Context, tx *sql.Tx, r alertPolicy, item p.AlertEvent, muted bool) (string, error) {
	if len(r.Channels) == 0 {
		return "disabled", nil
	}
	if muted {
		return "muted", nil
	}
	if !x.s.cfg.active["messages"] || !validNoticeChannels(r.Channels, x.s.availableChannels()) {
		return "unavailable", nil
	}
	actor, err := x.s.scheduledReader(ctx, tx, r.actor)
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, identity.ErrExpired) {
		return "unavailable", nil
	}
	if err != nil {
		return "", err
	}
	if !actor.allowed("messages.send") || !actor.allowed("observability.manage") {
		return "unavailable", nil
	}
	title, phase := "告警触发", "trigger"
	if item.State == "recovered" {
		title, phase = "告警恢复", "recovery"
	}
	priority := map[string]int{"info": 0, "warning": 1, "critical": 2}[item.Level]
	in := p.AnnouncementInput{
		EventID: "monitor." + item.ID + "." + phase, Kind: "alert", Audience: "user", Recipients: r.Recipients, Channels: r.Channels, Target: "/observability?alert=" + item.ID, Priority: priority,
		Subject: title + " · " + item.Name, Body: fmt.Sprintf("%s，节点 %s，指标 %s，当前值 %.4g，告警等级 %s。请在运行监控中查看。", title, item.Node, item.Metric, item.Value, item.Level),
	}
	recipients, err := x.s.recipients(ctx, tx, in, r.actor, "")
	if err != nil {
		return "", err
	}
	if len(recipients) == 0 {
		return "unavailable", nil
	}
	if err = x.s.announceAlert(ctx, tx, r.actor, in); err != nil {
		return "", err
	}
	return "queued", nil
}

type alertState struct {
	rule, node, event string
	since, last       int64
}

func scanAlertState(row scanner) (s alertState, err error) {
	err = row.Scan(&s.rule, &s.node, &s.since, &s.last, &s.event)
	return
}

func (x *observationRuntime) evaluate(ctx context.Context, snap p.MonitorSnapshot) error {
	values := map[string]float64{}
	for _, m := range snap.Metrics {
		if m.Available {
			values[m.Key] = m.Value
		}
	}
	now := snap.At
	// 节点心跳、规则游标、事件和通知共同提交。Settings 变更也持有同一个系统行锁。
	return storage.Write(ctx, x.s.db, func(tx *sql.Tx) error {
		if err := x.s.lockSystem(ctx, tx); err != nil {
			return err
		}
		if err := persistNode(ctx, tx, snap.Node); err != nil {
			return err
		}
		rules, err := storage.List(ctx, tx, "SELECT actor_id,payload FROM kit_obs_rules ORDER BY rule_key", nil, func(row scanner) (r alertPolicy, err error) {
			var jsonText string
			if err = row.Scan(&r.actor, &jsonText); err == nil {
				err = json.Unmarshal([]byte(jsonText), &r.AlertRule)
			}
			return
		})
		if err != nil || len(rules) == 0 {
			return err
		}
		mutes, err := storage.List(ctx, tx, "SELECT payload FROM kit_obs_mutes WHERE until_at>?", []any{now}, observationJSON[p.AlertMute])
		if err != nil {
			return err
		}
		muted := map[string]bool{}
		for _, window := range mutes {
			if window.From <= now {
				muted[window.Rule] = true
			}
		}
		old, err := storage.List(ctx, tx, "SELECT rule_key,node_id,since_at,observed_at,event_id FROM kit_obs_states WHERE node_id=? OR node_id='_cluster'", []any{snap.Node.ID}, scanAlertState)
		if err != nil {
			return err
		}
		states := map[string]alertState{}
		for _, v := range old {
			states[v.rule] = v
		}
		for _, rule := range rules {
			if !rule.Enabled {
				continue
			}
			value, ok := values[rule.Metric]
			node := snap.Node.ID
			if strings.HasPrefix(rule.Metric, "jobs_") || strings.HasPrefix(rule.Metric, "events_") || rule.Metric == "offline_nodes" {
				node = "_cluster"
			}
			state, exists := states[rule.Key]
			if exists && state.last >= now {
				continue
			}
			if !ok {
				// 缺测不能证明持续超限，也不能据此恢复已经触发的告警。
				if exists && state.event == "" {
					if _, err = tx.ExecContext(ctx, "DELETE FROM kit_obs_states WHERE rule_key=? AND node_id=?", rule.Key, node); err != nil {
						return err
					}
				}
				continue
			}
			if !exists {
				state = alertState{node: node, rule: rule.Key, since: now}
			}
			mute := muted[""] || muted[rule.Key]
			if !rule.matches(value) {
				if !exists {
					continue
				}
				if state.event != "" {
					if err = x.recoverEvent(ctx, tx, rule, state.event, value, mute, now); err != nil {
						return err
					}
				}
				if _, err = tx.ExecContext(ctx, "DELETE FROM kit_obs_states WHERE rule_key=? AND node_id=?", rule.Key, node); err != nil {
					return err
				}
				continue
			}
			if state.event == "" {
				// 中间没有足够的新样本时，不能把进程停机时间计入连续超限时长。
				if now-state.last > 30 {
					state.since = now
				}
				if now-state.since >= rule.Seconds {
					event := p.AlertEvent{ID: identity.ID(), Node: node, Rule: rule.Key, Name: rule.Name, Metric: rule.Metric, Level: rule.Level,
						Value: value, Compare: rule.Compare, Threshold: rule.Threshold, StartedAt: state.since, FiredAt: now, State: "firing"}
					event.Delivery, err = x.notify(ctx, tx, rule, event, mute)
					if err != nil {
						return err
					}
					if err = storeAlert(ctx, tx, &event); err != nil {
						return err
					}
					if err = logAlert(ctx, tx, event.ID, "", "firing", event.Delivery, now); err != nil {
						return err
					}
					state.event = event.ID
				}
			} else if !mute {
				event, err := readAlert(ctx, tx, state.event)
				if err != nil {
					return err
				}
				if event.State == "firing" && (event.Delivery == "muted" || event.Delivery == "unavailable") {
					delivery, err := x.notify(ctx, tx, rule, event, false)
					if err != nil {
						return err
					}
					if delivery != event.Delivery {
						event.Delivery = delivery
						if err = storeAlert(ctx, tx, &event); err != nil {
							return err
						}
						if err = logAlert(ctx, tx, event.ID, "", "delivery", delivery, now); err != nil {
							return err
						}
					}
				}
			}
			if exists {
				_, err = tx.ExecContext(ctx, "UPDATE kit_obs_states SET since_at=?,observed_at=?,event_id=? WHERE rule_key=? AND node_id=?", state.since, now, state.event, rule.Key, node)
			} else {
				_, err = tx.ExecContext(ctx, "INSERT INTO kit_obs_states(rule_key,node_id,since_at,observed_at,event_id) VALUES(?,?,?,?,?)", rule.Key, node, state.since, now, state.event)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}

func (x *observationRuntime) recoverEvent(ctx context.Context, tx *sql.Tx, r alertPolicy, id string, value float64, muted bool, now int64) error {
	item, err := readAlert(ctx, tx, id)
	if err != nil || item.State == "closed" {
		return err
	}
	item.State, item.RecoveredAt = "recovered", now
	deliver := "disabled"
	if item.Delivery == "queued" {
		recovery := item
		recovery.Value = value
		deliver, err = x.notify(ctx, tx, r, recovery, muted)
		if err != nil {
			return err
		}
	}
	item.RecoveryDelivery, item.RecoveryValue = deliver, value
	if err = storeAlert(ctx, tx, &item); err != nil {
		return err
	}
	return logAlert(ctx, tx, id, "", "recovered", deliver, now)
}
