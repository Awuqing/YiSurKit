package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

// 每次处理至多 50 个接收人。游标、阅读记录和投递计划在同一事务内提交。
func (s *Server) expandNotice(ctx context.Context, tx *sql.Tx, id string) error {
	now := s.now()
	var sender, last, data string
	var due int64
	var occurrence int
	err := tx.QueryRowContext(ctx, `SELECT sender_id,last_id,payload,next_at,occurrence FROM kit_announcements
   WHERE id=? AND state='scheduled' AND next_at<=?`+lockRow(s.db), id, now).Scan(&sender, &last, &data, &due, &occurrence)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var payload announcementPayload
	if err = json.Unmarshal([]byte(data), &payload); err != nil {
		return err
	}
	in := payload.Input
	if in.ExpiresAt != 0 && in.ExpiresAt <= now {
		_, err = tx.ExecContext(ctx, "UPDATE kit_announcements SET state='expired',next_at=0 WHERE id=?", id)
		return err
	}
	recipients, err := s.recipients(ctx, tx, in, sender, last)
	if err != nil {
		return err
	}
	for _, r := range recipients[:min(50, len(recipients))] {
		v, err := noticeContact(ctx, tx, r.uid)
		if err != nil {
			return err
		}
		ready := v.due(now, in.Priority)
		if payload.SampleLanguage != "" {
			v.Language = payload.SampleLanguage
		}
		targets, err := deliveryChannels(ctx, tx, r.uid, v, in.Channels)
		if err != nil {
			return err
		}
		for _, target := range targets {
			channel, _, _ := strings.Cut(target, ":")
			text, e := renderNotice(payload.Template, in.Values, channel, v.Language, r.name)
			item := p.NoticeDelivery{ID: identity.ID(), NoticeID: id, UserID: r.uid, Channel: channel, Subject: text.Subject, Body: text.Body, State: "waiting", DueAt: ready}
			switch {
			case !v.allows(in.Kind, channel):
				item.State, item.Reason = "skipped", "preference"
			case in.ExpiresAt > 0 && ready >= in.ExpiresAt:
				item.State, item.Reason = "skipped", "expired"
			case e != nil:
				item.State, item.Reason, item.Subject, item.Body = "failed", "template", in.Subject, ""
			case channel == "inbox":
				item.State, item.SentAt, item.Route, item.Attempts = "delivered", ready, channel, 1
				if ready > now {
					item.State, item.SentAt, item.Attempts = "waiting", 0, 0
				}
				if _, err = tx.ExecContext(ctx, `INSERT INTO kit_inbox(id,user_id,kind,subject,body,target,created_at,expires_at,pinned,needs_confirm,priority,notice_id,delivery_id)
          VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`, identity.ID(), r.uid, in.Kind, text.Subject, text.Body, in.Target, ready, in.ExpiresAt, in.Pinned, in.Confirm, in.Priority, id, item.ID); err != nil {
					return err
				}
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO kit_message_deliveries(id,notice_id,user_id,occurrence,channel,route,state,reason,subject,body,
         attempts,generation,due_at,sent_at,duration_ms,cost_micros) VALUES(?,?,?,?,?,?,?,?,?,?,?,0,?,?,0,0)`,
				item.ID, id, r.uid, occurrence, target, item.Route, item.State, item.Reason, item.Subject, item.Body, item.Attempts, ready, item.SentAt); err != nil {
				return err
			}
		}
		last = r.uid
	}
	state := "scheduled"
	if len(recipients) <= 50 {
		last = ""
		if occurrence <= in.Repeat {
			occurrence++
			due += int64(in.Interval)
		} else {
			state, due = "published", 0
		}
	}
	_, err = tx.ExecContext(ctx, "UPDATE kit_announcements SET state=?,next_at=?,occurrence=?,last_id=? WHERE id=?", state, due, occurrence, last, id)
	return err
}
