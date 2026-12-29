package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/notify"
	"github.com/Awuqing/YiSurKit/server/pkg/outbox"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

type outboundNotice struct {
	id, channel, uid, route, template, kind string
	attempts, generation                    int
	priority                                int
	message                                 notify.Message
	attachmentID                            string
	fileDigest                              string
}

// 最后一次检查发生在取得投递租约之后。只向此刻仍有效、且由本人订阅的联系地址发送。
func (s *Server) claimNotice(ctx context.Context, item outbox.Message) (v outboundNotice, send bool, err error) {
	err = storage.Write(ctx, s.db, func(tx *sql.Tx) error {
		if err := s.lockSystem(ctx, tx); err != nil {
			return err
		}
		v.id = string(item.Payload)
		var state, notice, payload, phoneKey string
		var disabled bool
		var expires int64
		err := tx.QueryRowContext(ctx, `SELECT d.user_id,d.channel,d.subject,d.body,d.state,d.attempts,d.generation,a.state,a.expires_at,a.payload,
     coalesce(u.disabled,1),coalesce(u.phone_key,'') FROM kit_message_deliveries d JOIN kit_announcements a ON a.id=d.notice_id
     LEFT JOIN users u ON u.id=d.user_id WHERE d.id=?`, v.id).
			Scan(&v.uid, &v.channel, &v.message.Subject, &v.message.Body, &state, &v.attempts, &v.generation, &notice, &expires, &payload, &disabled, &phoneKey)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if deliveryKey(v.id, v.generation) != item.Key {
			return nil
		}
		stop := func(status, reason string) error {
			_, err := tx.ExecContext(ctx, "UPDATE kit_message_deliveries SET state=?,reason=? WHERE id=? AND generation=?", status, reason, v.id, v.generation)
			return err
		}
		// 上一进程可能已经把消息交给渠道。等待人工核对，不在结果不明时再次发送。
		if state == "sending" {
			// 为未能写回结果的这次投递保留序号，防止补发复用旧回执。
			_, err := tx.ExecContext(ctx, "UPDATE kit_message_deliveries SET state='unknown',reason='interrupted',attempts=attempts+1,sent_at=? WHERE id=? AND generation=? AND state='sending'", s.now(), v.id, v.generation)
			return err
		}
		if state != "queued" {
			return nil
		}
		if notice == "recalled" || expires != 0 && expires <= s.now() {
			return stop("canceled", "expired")
		}
		if disabled {
			return stop("skipped", "disabled")
		}
		var plan announcementPayload
		if err = json.Unmarshal([]byte(payload), &plan); err != nil {
			return err
		}
		v.kind, v.template, v.priority = plan.Input.Kind, plan.Input.Template, plan.Input.Priority
		var device string
		v.channel, device, _ = strings.Cut(v.channel, ":")
		pref, err := noticeContact(ctx, tx, v.uid)
		if err != nil {
			return err
		}
		if !pref.allows(v.kind, v.channel) {
			return stop("skipped", "preference")
		}
		if due := pref.due(s.now(), v.priority); due > s.now() {
			_, err = tx.ExecContext(ctx, "UPDATE kit_message_deliveries SET state='waiting',due_at=?,generation=generation+1,reason='quiet' WHERE id=?", due, v.id)
			return err
		}
		v.route = v.channel
		preferred := slices.Contains(plan.Input.PreferBackup, v.channel)
		if preferred && v.attempts == 0 || !preferred && v.attempts > 0 && s.cfg.Senders[v.channel+"_backup"] != nil {
			v.route = v.channel + "_backup"
		}
		if s.cfg.Senders[v.route] == nil {
			return stop("failed", "unavailable")
		}
		v.message.ID = v.id
		if len(s.messages().receiptKeys[v.route]) != 0 {
			v.message.Attempt = v.attempts + 1
		}
		switch v.channel {
		case "email":
			v.message.To, err = s.noticeEmail(ctx, tx, v.uid)
			if err != nil {
				return err
			}
			v.message.HTML = plan.Input.HTML
			if a := plan.Attachment; a.ID != "" {
				if !slices.Contains([]string{"email", "email_backup"}, v.route) {
					return stop("failed", "attachment")
				}
				q := "SELECT EXISTS(SELECT 1 FROM kit_files WHERE id=? AND owner=? AND digest=? AND size=?"
				if s.oxs() != nil {
					q += " AND NOT EXISTS(SELECT 1 FROM kit_oxs_media WHERE file_id=kit_files.id AND (trashed_at>0 OR (expires_at<>0 AND expires_at<=?)))"
				}
				args := []any{a.ID, a.OwnerID, a.Digest, a.Size}
				if s.oxs() != nil {
					args = append(args, s.now())
				}
				var valid bool
				if err = tx.QueryRowContext(ctx, q+")", args...).Scan(&valid); err != nil {
					return err
				}
				if !valid {
					return stop("failed", "attachment")
				}
				v.message.Attachment = &notify.Attachment{Name: a.Name}
				v.attachmentID, v.fileDigest = a.ID, a.Digest
			}
		case "sms", "push":
			if v.channel == "sms" {
				route, ok, e := s.noticeSMS(ctx, tx, plan, v.route)
				if e != nil {
					return e
				}
				if !ok {
					return stop("failed", "template")
				}
				v.message.SMS = route
			}
			box := pref.phone
			purpose := v.uid + ":" + v.channel
			if v.channel == "push" {
				box = pref.push
				if device != "" {
					err := tx.QueryRowContext(ctx, "SELECT token_box FROM kit_message_devices WHERE id=? AND user_id=?", device, v.uid).Scan(&box)
					if errors.Is(err, sql.ErrNoRows) {
						return stop("skipped", "contact")
					}
					if err != nil {
						return err
					}
					purpose += ":" + device
				}
			}
			if box != "" {
				keys, e := s.contactKeys()
				if e != nil {
					return e
				}
				v.message.To, e = keys.Open(purpose, box)
				if e != nil || v.channel == "sms" && s.auth.PhoneKey(v.message.To) != phoneKey {
					return stop("failed", "contact")
				}
				if v.channel == "push" {
					used, e := pushConflict(ctx, tx, s.tokenKey(v.message.To), v.uid, device)
					if e != nil {
						return e
					}
					if used {
						return stop("skipped", "contact")
					}
				}
			}
		default:
			v.message.To = v.uid
		}
		if v.message.To == "" {
			return stop("skipped", "contact")
		}
		if err = identity.Updated(tx.ExecContext(ctx, `UPDATE kit_message_deliveries SET state='sending',route=?,reason='' WHERE id=? AND state='queued' AND generation=?`, v.route, v.id, v.generation)); err != nil {
			return err
		}
		send = true
		return nil
	})
	return
}

func deliveryKey(id string, generation int) string { return id + "-" + strconv.Itoa(generation) }
func (s *Server) throttleNotice(ctx context.Context, v outboundNotice) bool {
	recipientLimit := int(8)
	if v.priority == 2 {
		recipientLimit = 20
	}
	for _, bucket := range []struct {
		key   string
		limit int
	}{
		{"recipient:" + v.uid + ":" + v.channel, recipientLimit},
		{"kind:" + v.kind + ":" + v.uid, 20},
		{"template:" + v.template + ":" + v.channel, 500},
		{"channel:" + v.channel, 1000},
	} {
		ok, err := s.cfg.Cache.Allow(ctx, identity.MAC(s.auth.Secret, "messages:"+bucket.key), bucket.limit, time.Minute)
		if err != nil || !ok {
			return true
		}
	}
	return false
}

func (s *Server) dispatchNotice(ctx context.Context, item outbox.Message) error {
	v, send, err := s.claimNotice(ctx, item)
	if err != nil || !send {
		return err
	}
	start := time.Now()
	state, reason, delta := "submitted", "", 1
	due := s.now()
	switch {
	case s.throttleNotice(ctx, v):
		state, reason, delta, due = "waiting", "throttled", 0, due+60
	case v.attachmentID != "":
		data, e := s.cfg.Files.Get(ctx, v.attachmentID)
		if e != nil || fmt.Sprintf("%x", digest(string(data))) != v.fileDigest {
			state, reason, delta = "failed", "attachment", 0
		} else {
			v.message.Attachment.Data = data
		}
	}
	if state == "submitted" {
		if err = s.cfg.Senders[v.route].Send(ctx, v.message); err != nil {
			switch {
			case errors.Is(err, notify.ErrUnknown) || ctx.Err() != nil:
				state, reason = "unknown", "uncertain"
			case v.attempts >= 2:
				state, reason = "failed", "rejected"
			default:
				state, reason, due = "waiting", "retry", s.now()+(30<<v.attempts)
			}
		}
	}
	follow, stop := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer stop()
	return identity.Updated(s.db.ExecContext(follow, `UPDATE kit_message_deliveries SET state=?,reason=?,attempts=attempts+?,generation=generation+1,due_at=?,
  sent_at=CASE WHEN ?=1 THEN ? ELSE sent_at END,duration_ms=duration_ms+?
  WHERE id=? AND generation=? AND state='sending'`, state, reason, delta, due, delta, s.now(), time.Since(start).Milliseconds(), v.id, v.generation))
}
