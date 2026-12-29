package platform

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"slices"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/monitor"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func handleAlertSettings(c *request, _ p.Empty) (v p.AlertSettings, err error) {
	v.Rules, err = storage.List(c.ctx(), c.s.db, "SELECT payload FROM kit_obs_rules ORDER BY rule_key", nil, observationJSON[p.AlertRule])
	if err == nil {
		v.Mutes, err = storage.List(c.ctx(), c.s.db, "SELECT payload FROM kit_obs_mutes WHERE until_at>? ORDER BY until_at,mute_key", []any{c.now()}, observationJSON[p.AlertMute])
	}
	return
}

func handleAlertRecipients(c *request, in p.RecipientSearch) (v p.AlertRecipients, err error) {
	if !c.allowed("observability.respond") && (!c.allowed("observability.manage") || !c.allowed("messages.send")) {
		return v, denied
	}
	q := "SELECT id,name FROM kit_accounts WHERE disabled=0"
	var args []any
	if in.Name != "" {
		q += " AND (id=? OR REPLACE(name,?,'')<>name)"
		args = []any{in.Name, in.Name}
	}
	v.Items, v.Total, err = page(c, in.Page, q+" ORDER BY name,id", args, func(row scanner) (r p.AlertRecipient, e error) { e = row.Scan(&r.ID, &r.Name); return })
	return
}

func withinLimit(ctx context.Context, tx *sql.Tx, statement string, limit int) error {
	var n int
	if err := tx.QueryRowContext(ctx, statement).Scan(&n); err != nil {
		return err
	}
	if n >= limit {
		return fail(409, "alert_capacity", "请先清理不再使用的告警配置")
	}
	return nil
}

func handleSaveAlertRule(c *request, in p.AlertRule) (p.AlertRule, error) {
	key := c.path("key")
	if !validKey(key) || in.Key != "" && key != in.Key || !textOK(in.Name, 80) || strings.ContainsAny(in.Name, "{}") ||
		!monitor.ValidMetric(in.Metric) || math.IsNaN(in.Threshold) || math.IsInf(in.Threshold, 0) || in.Threshold < 0 || in.Threshold > 1e18 ||
		!slices.Contains([]string{"gt", "gte", "lt", "lte"}, in.Compare) || in.Seconds < 0 || in.Seconds > 86400 ||
		!slices.Contains([]string{"info", "warning", "critical"}, in.Level) || len(in.Recipients) > 20 || (len(in.Channels) == 0) != (len(in.Recipients) == 0) {
		return in, bad("rule")
	}
	in.Key = key
	return mutate(c, nil, key, func(tx *sql.Tx) (p.AlertRule, error) {
		if len(in.Channels) > 0 {
			if !c.s.cfg.active["messages"] || !c.allowed("messages.send") {
				return in, denied
			}
			if !validNoticeChannels(in.Channels, c.s.availableChannels()) {
				return in, bad("channels")
			}
			slices.Sort(in.Channels)
			slices.Sort(in.Recipients)
			in.Recipients = slices.Compact(in.Recipients)
			for _, uid := range in.Recipients {
				if !textOK(uid, 128) {
					return in, bad("recipients")
				}
			}
			users, err := c.s.recipients(c.ctx(), tx, p.AnnouncementInput{Audience: "user", Recipients: in.Recipients}, c.login.UserID, "")
			if err != nil {
				return in, err
			}
			if len(users) != len(in.Recipients) {
				return in, bad("recipients")
			}
		}
		if in.Channels == nil {
			in.Channels = []string{}
		}
		if in.Recipients == nil {
			in.Recipients = []string{}
		}
		old, err := observationJSON[p.AlertRule](tx.QueryRowContext(c.ctx(), "SELECT payload FROM kit_obs_rules WHERE rule_key=?", key))
		fresh := errors.Is(err, sql.ErrNoRows)
		if err != nil && !fresh {
			return in, err
		}
		if old.Revision != in.Revision {
			return in, conflict
		}
		in.Revision++
		if fresh {
			if err = withinLimit(c.ctx(), tx, "SELECT COUNT(*) FROM kit_obs_rules", 100); err != nil {
				return in, err
			}
			_, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_obs_rules(rule_key,actor_id,payload) VALUES(?,?,?)", key, c.login.UserID, encoded(in))
		} else {
			if err = retireAlert(c, tx, key, "rule_changed"); err != nil {
				return in, err
			}
			_, err = tx.ExecContext(c.ctx(), "UPDATE kit_obs_rules SET actor_id=?,payload=? WHERE rule_key=?", c.login.UserID, encoded(in), key)
		}
		return in, err
	})
}

func retireAlert(c *request, tx *sql.Tx, key, action string) error {
	events, err := storage.List(c.ctx(), tx, "SELECT payload FROM kit_obs_events WHERE rule_key=? AND state IN ('firing','acknowledged')", []any{key}, observationJSON[p.AlertEvent])
	if err != nil {
		return err
	}
	for _, item := range events {
		item.State, item.ClosedAt = "closed", c.now()
		if err = storeAlert(c.ctx(), tx, &item); err != nil {
			return err
		}
		if err = logAlert(c.ctx(), tx, item.ID, c.login.UserID, action, "", c.now()); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(c.ctx(), "DELETE FROM kit_obs_states WHERE rule_key=?", key)
	return err
}

func handleDeleteAlertRule(c *request, in p.Revision) (p.Empty, error) {
	key := c.path("key")
	return mutate(c, nil, key, func(tx *sql.Tx) (p.Empty, error) {
		var out p.Empty
		r, err := observationJSON[p.AlertRule](tx.QueryRowContext(c.ctx(), "SELECT payload FROM kit_obs_rules WHERE rule_key=?", key))
		if err != nil {
			return out, err
		}
		if in.Revision != r.Revision {
			return out, conflict
		}
		if err = retireAlert(c, tx, key, "rule_deleted"); err != nil {
			return out, err
		}
		if _, err = tx.ExecContext(c.ctx(), "DELETE FROM kit_obs_mutes WHERE rule_key=?", key); err != nil {
			return out, err
		}
		_, err = tx.ExecContext(c.ctx(), "DELETE FROM kit_obs_rules WHERE rule_key=?", key)
		return out, err
	})
}

func handleSaveAlertMute(c *request, in p.AlertMute) (p.AlertMute, error) {
	key := c.path("key")
	if !validKey(key) || in.Key != "" && key != in.Key || in.Rule != "" && !validKey(in.Rule) || !textOK(in.Reason, 160) || in.From <= 0 || in.Until <= in.From || in.Until <= c.now() || in.Until > c.now()+366*86400 {
		return in, bad("window")
	}
	in.Key = key
	return mutate(c, nil, key, func(tx *sql.Tx) (p.AlertMute, error) {
		if in.Rule != "" {
			var r string
			if err := tx.QueryRowContext(c.ctx(), "SELECT rule_key FROM kit_obs_rules WHERE rule_key=?", in.Rule).Scan(&r); err != nil {
				return in, err
			}
		}
		old, err := observationJSON[p.AlertMute](tx.QueryRowContext(c.ctx(), "SELECT payload FROM kit_obs_mutes WHERE mute_key=?", key))
		fresh := errors.Is(err, sql.ErrNoRows)
		if err != nil && !fresh {
			return in, err
		}
		if old.Revision != in.Revision {
			return in, conflict
		}
		in.Revision++
		if fresh {
			if _, err = tx.ExecContext(c.ctx(), "DELETE FROM kit_obs_mutes WHERE until_at<=?", c.now()); err != nil {
				return in, err
			}
			if err = withinLimit(c.ctx(), tx, "SELECT COUNT(*) FROM kit_obs_mutes", 200); err != nil {
				return in, err
			}
			_, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_obs_mutes(mute_key,rule_key,until_at,payload) VALUES(?,?,?,?)", key, in.Rule, in.Until, encoded(in))
		} else {
			_, err = tx.ExecContext(c.ctx(), "UPDATE kit_obs_mutes SET rule_key=?,until_at=?,payload=? WHERE mute_key=?", in.Rule, in.Until, encoded(in), key)
		}
		return in, err
	})
}

func handleDeleteAlertMute(c *request, in p.Revision) (p.Empty, error) {
	key := c.path("key")
	return mutate(c, nil, key, func(tx *sql.Tx) (p.Empty, error) {
		old, err := observationJSON[p.AlertMute](tx.QueryRowContext(c.ctx(), "SELECT payload FROM kit_obs_mutes WHERE mute_key=?", key))
		if err != nil {
			return p.Empty{}, err
		}
		if in.Revision != old.Revision {
			return p.Empty{}, conflict
		}
		_, err = tx.ExecContext(c.ctx(), "DELETE FROM kit_obs_mutes WHERE mute_key=?", key)
		return p.Empty{}, err
	})
}

// 仅用于下方固定字段的精确匹配，字段名不来自请求。
func monitorField(db *sql.DB, key string) string {
	switch storage.DialectFor(db) {
	case storage.MySQL:
		return "JSON_UNQUOTE(JSON_EXTRACT(payload,'$." + key + "'))"
	case storage.PostgreSQL:
		return "(payload::jsonb ->> '" + key + "')"
	default:
		return "json_extract(payload,'$." + key + "')"
	}
}
func handleAlertEvents(c *request, in p.AlertSearch) (v p.AlertEvents, err error) {
	q := "SELECT payload FROM kit_obs_events WHERE 1=1"
	var args []any
	if in.ID != "" {
		q += " AND id=?"
		args = append(args, in.ID)
	}
	if in.Level != "" {
		q += " AND " + monitorField(c.s.db, "level") + "=?"
		args = append(args, in.Level)
	}
	if in.Node != "" {
		q += " AND " + monitorField(c.s.db, "node") + "=?"
		args = append(args, in.Node)
	}
	if in.State != "" {
		q += " AND state=?"
		args = append(args, in.State)
	}
	if in.Rule != "" {
		q += " AND rule_key=?"
		args = append(args, in.Rule)
	}
	v.Items, v.Total, err = page(c, in.Page, q+" ORDER BY fired_at DESC,id", args, observationJSON[p.AlertEvent])
	return
}
func handleAlertHistory(c *request, _ p.Empty) (p.AlertHistory, error) {
	items, err := storage.List(c.ctx(), c.s.db, "SELECT payload FROM kit_obs_history WHERE target_id=? ORDER BY created_at DESC,id DESC LIMIT 200", []any{c.path("id")}, observationJSON[p.AlertHistoryItem])
	return p.AlertHistory{Items: items}, err
}
func handleRespondAlert(c *request, in p.AlertAction) (p.AlertEvent, error) {
	id := c.path("id")
	if len(in.Note) > 2048 || strings.ContainsRune(in.Note, 0) || in.Action == "close" && strings.TrimSpace(in.Note) == "" {
		return p.AlertEvent{}, bad("note")
	}
	return mutate(c, nil, id, func(tx *sql.Tx) (p.AlertEvent, error) {
		v, err := readAlert(c.ctx(), tx, id)
		if err != nil {
			return v, err
		}
		if in.Revision != v.Revision {
			return v, conflict
		}
		switch in.Action {
		case "acknowledge":
			if v.State != "firing" {
				return v, conflict
			}
			v.State, v.AcknowledgedAt = "acknowledged", c.now()
		case "close":
			if v.State == "closed" {
				return v, conflict
			}
			v.State, v.ClosedAt = "closed", c.now()
		default:
			return v, bad("action")
		}
		if err = storeAlert(c.ctx(), tx, &v); err != nil {
			return v, err
		}
		return v, logAlert(c.ctx(), tx, id, c.login.UserID, v.State, in.Note, c.now())
	})
}
func handleAlertIncidents(c *request, in p.Page) (v p.AlertIncidents, err error) {
	return searchIncidents(c, p.IncidentSearch{Page: in})
}
func searchIncidents(c *request, in p.IncidentSearch) (v p.AlertIncidents, err error) {
	q := "SELECT payload FROM kit_obs_incidents WHERE 1=1"
	var args []any
	if in.ID != "" {
		q += " AND id=?"
		args = append(args, in.ID)
	}
	for _, filter := range []struct{ key, value string }{{"state", in.State}, {"ownerId", in.OwnerID}, {"eventId", in.EventID}} {
		if filter.value != "" {
			q += " AND " + monitorField(c.s.db, filter.key) + "=?"
			args = append(args, filter.value)
		}
	}
	v.Items, v.Total, err = page(c, in.Page, q+" ORDER BY updated_at DESC,id", args, observationJSON[p.AlertIncident])
	return
}

func handleSaveIncident(c *request, in p.AlertIncident) (p.AlertIncident, error) {
	if !textOK(in.Title, 160) || !textOK(in.OwnerID, 128) || len(in.Progress) > 4096 || len(in.Resolution) > 4096 || len(in.Review) > 4096 || strings.ContainsRune(in.Progress+in.Resolution+in.Review, 0) ||
		!slices.Contains([]string{"open", "investigating", "resolved", "reviewed"}, in.State) ||
		(in.State == "resolved" || in.State == "reviewed") && strings.TrimSpace(in.Resolution) == "" || in.State == "reviewed" && strings.TrimSpace(in.Review) == "" {
		return in, bad("incident")
	}
	fresh := in.ID == ""
	if fresh {
		in.ID = identity.ID()
	}
	return mutate(c, nil, in.ID, func(tx *sql.Tx) (p.AlertIncident, error) {
		if err := c.s.checkAssignee(c.ctx(), tx, in.OwnerID, "observability.respond"); err != nil {
			return in, err
		}
		now := c.now()
		old := p.AlertIncident{CreatedAt: now}
		if fresh {
			if in.EventID != "" {
				if _, err := readAlert(c.ctx(), tx, in.EventID); err != nil {
					return in, err
				}
			}
		} else {
			var err error
			old, err = observationJSON[p.AlertIncident](tx.QueryRowContext(c.ctx(), "SELECT payload FROM kit_obs_incidents WHERE id=?", in.ID))
			if err != nil {
				return in, err
			}
			if in.EventID != old.EventID {
				return in, conflict
			}
		}
		if in.Revision != old.Revision {
			return in, conflict
		}
		in.Revision++
		in.UpdatedAt, in.CreatedAt = now, old.CreatedAt
		var err error
		if fresh {
			_, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_obs_incidents(id,updated_at,payload) VALUES(?,?,?)", in.ID, now, encoded(in))
		} else {
			_, err = tx.ExecContext(c.ctx(), "UPDATE kit_obs_incidents SET updated_at=?,payload=? WHERE id=?", now, encoded(in), in.ID)
		}
		if err != nil {
			return in, err
		}
		note := strings.Join([]string{in.OwnerID, in.Progress, in.Resolution, in.Review}, "\n")
		return in, logAlert(c.ctx(), tx, in.ID, c.login.UserID, in.State, note, now)
	})
}
