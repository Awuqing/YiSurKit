package platform

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/notify"
	"github.com/Awuqing/YiSurKit/server/pkg/outbox"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

type messageRuntime struct {
	queue       *outbox.Queue
	receiptKeys map[string][]byte
	mu          sync.Mutex
	cancel      context.CancelFunc
	stopped     bool
	done        chan struct{}
}

func setupMessages(ctx context.Context, s *Server) error {
	keys, err := s.messageReceiptKeys()
	if err != nil {
		return err
	}
	if err := migrateModule(ctx, s, "messages", inboxSchema, messageSchema, receiptSchema, pushDevicesSchema, smsMappingSchema, defaultPushSchema); err != nil {
		return err
	}
	if err := s.indexDefaultPush(ctx); err != nil {
		return err
	}
	queue, err := outbox.Open(ctx, s.db, "kit.notifications", outbox.Options{Lease: 45 * time.Second, PollInterval: 500 * time.Millisecond})
	if err != nil {
		return err
	}
	if !s.cfg.Local {
		senders := maps.Clone(s.cfg.Senders)
		if senders == nil {
			senders = map[string]notify.Sender{}
		}
		if addr := s.env("NOTIFY_SMTP_BACKUP_ADDR"); addr != "" {
			mail := notify.Mail{Address: addr, From: s.env("NOTIFY_SMTP_BACKUP_FROM"), Username: s.env("NOTIFY_SMTP_BACKUP_USERNAME"), Password: s.env("NOTIFY_SMTP_BACKUP_PASSWORD")}
			if _, _, e := net.SplitHostPort(addr); e != nil || mail.From == "" || (mail.Username == "") != (mail.Password == "") || senders["email_backup"] != nil {
				return errors.New("备用邮件账号配置无效或与备用邮件中继重复")
			}
			senders["email_backup"] = mail
		}
		for _, prefix := range []string{"NOTIFY_SMS", "NOTIFY_SMS_BACKUP"} {
			if vendor := s.env(prefix + "_VENDOR"); vendor != "" && ((vendor != "aliyun" && vendor != "tencent") || s.env(prefix+"_SIGNATURE") == "") {
				return errors.New("请核对短信中继供应商及签名")
			}
		}
		for _, k := range []string{"dingtalk", "feishu", "wecom"} {
			prefix := "NOTIFY_" + strings.ToUpper(k)
			if address := s.env(prefix + "_URL"); address != "" {
				token := s.env(prefix + "_TOKEN")
				if token == "" || !strings.HasPrefix(address, "https://") {
					return errors.New("通知中继需要 HTTPS 地址和令牌")
				}
				senders[k] = notify.Gateway{URL: address, Token: token}
			}
		}
		s.cfg.Senders = senders
	}
	s.modules["messages"] = &messageRuntime{queue: queue, receiptKeys: keys}
	return nil
}
func (s *Server) messages() *messageRuntime { return s.modules["messages"].(*messageRuntime) }
func stopMessages(s *Server) {
	r := s.messages()
	r.mu.Lock()
	r.stopped = true
	done := r.done
	if r.cancel != nil {
		r.cancel()
	}
	r.mu.Unlock()
	if done != nil {
		<-done
	}
}

// 网络投递与其他模块的定时任务分离。Stop 会先取消消费并等待最后一次状态写回。
func processMessages(ctx context.Context, s *Server) {
	r := s.messages()
	r.mu.Lock()
	if !r.stopped && r.done == nil && len(s.cfg.Senders) > 0 {
		work, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		r.cancel, r.done = cancel, done
		go func() {
			defer func() {
				r.mu.Lock()
				close(done)
				r.cancel, r.done = nil, nil
				r.mu.Unlock()
				cancel()
			}()
			_ = r.queue.Run(work, s.dispatchNotice)
		}()
	}
	r.mu.Unlock()
	// 未完成的计划保留在数据库中，下次唤醒继续执行。
	if s.scheduleMessages(ctx) != nil {
		return
	}
}

func (s *Server) scheduleMessages(ctx context.Context) error {
	now := s.now()
	var due bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM kit_announcements WHERE state='scheduled' AND next_at<=?)
 OR EXISTS(SELECT 1 FROM kit_message_deliveries WHERE state='waiting' AND due_at<=?)`, now, now).Scan(&due)
	if err != nil || !due {
		return err
	}
	return storage.Write(ctx, s.db, func(tx *sql.Tx) error {
		if err := s.lockSystem(ctx, tx); err != nil {
			return err
		}
		var id string
		err := tx.QueryRowContext(ctx, "SELECT id FROM kit_announcements WHERE state='scheduled' AND next_at<=? ORDER BY next_at,id LIMIT 1", now).Scan(&id)
		if err == nil {
			if err = s.expandNotice(ctx, tx, id); err != nil {
				return err
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		type entry struct {
			id, channel, notice string
			generation          int
			expires             int64
		}
		list, err := storage.List(ctx, tx, `SELECT d.id,d.channel,a.state,d.generation,a.expires_at FROM kit_message_deliveries d
      JOIN kit_announcements a ON a.id=d.notice_id WHERE d.state='waiting' AND d.due_at<=? ORDER BY d.due_at,d.id LIMIT 100`, []any{now},
			func(row scanner) (v entry, e error) {
				e = row.Scan(&v.id, &v.channel, &v.notice, &v.generation, &v.expires)
				return
			})
		if err != nil {
			return err
		}
		for _, v := range list {
			var result sql.Result
			switch {
			case v.notice == "recalled" || v.expires != 0 && v.expires <= now:
				result, err = tx.ExecContext(ctx, "UPDATE kit_message_deliveries SET state='canceled',reason='expired' WHERE id=? AND state='waiting'", v.id)
			case v.channel == "inbox":
				result, err = tx.ExecContext(ctx, "UPDATE kit_message_deliveries SET state='delivered',attempts=1,sent_at=due_at WHERE id=? AND state='waiting'", v.id)
			default:
				if err = s.messages().queue.Enqueue(ctx, tx, deliveryKey(v.id, v.generation), []byte(v.id)); err != nil {
					return err
				}
				result, err = tx.ExecContext(ctx, "UPDATE kit_message_deliveries SET state='queued' WHERE id=? AND state='waiting'", v.id)
			}
			if err = identity.Updated(result, err); err != nil {
				return err
			}
		}
		return nil
	})
}
