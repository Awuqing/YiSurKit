package platform

import (
	"database/sql"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func listNoticeDeliveries(c *request, in p.DeliveryQuery) (out p.NoticeDeliveries, err error) {
	q := ` FROM kit_message_deliveries d JOIN kit_announcements a ON a.id=d.notice_id
   LEFT JOIN users u ON u.id=d.user_id LEFT JOIN kit_inbox i ON i.delivery_id=d.id
   LEFT JOIN kit_message_receipts r ON r.delivery_id=d.id AND r.attempt=d.attempts WHERE 1=1`
	var args []any
	if !c.session.Owner {
		q += " AND a.sender_id=?"
		args = append(args, c.login.UserID)
	}
	if in.NoticeID != "" {
		q += " AND d.notice_id=?"
		args = append(args, in.NoticeID)
	}
	if in.Channel != "" {
		q += " AND " + deliveryChannel + "=?"
		args = append(args, in.Channel)
	}
	if in.State != "" {
		q += " AND d.state=?"
		args = append(args, in.State)
	}
	if in.Unconfirmed {
		q += " AND i.needs_confirm=1 AND i.confirmed_at=0 AND i.created_at<=?"
		args = append(args, c.now())
	}
	out.Stats, err = storage.List(c.ctx(), c.s.db, `SELECT `+deliveryChannel+`,d.state,COUNT(*),SUM(d.duration_ms),SUM(d.cost_micros),
   SUM(d.attempts),COUNT(r.delivery_id),SUM(CASE WHEN r.received_at>d.sent_at AND d.sent_at>0 THEN r.received_at-d.sent_at ELSE 0 END)`+q+" GROUP BY "+deliveryChannel+",d.state ORDER BY 1,d.state", args, func(row scanner) (v p.DeliveryTotal, e error) {
		e = row.Scan(&v.Channel, &v.State, &v.Count, &v.DurationMS, &v.CostMicros, &v.Attempts, &v.Receipts, &v.ReceiptSeconds)
		return
	})
	if err != nil {
		return
	}
	out.Items, out.Total, err = page(c, in.Page, `SELECT d.id,d.notice_id,d.user_id,coalesce(u.display_name,''),d.subject,d.body,d.channel,d.route,d.state,d.reason,
 d.attempts,d.due_at,d.sent_at,coalesce(i.read_at,0),coalesce(i.confirmed_at,0),d.duration_ms,d.cost_micros,coalesce(r.received_at,0)`+q+" ORDER BY d.due_at DESC,d.id", args, func(row scanner) (v p.NoticeDelivery, e error) {
		e = row.Scan(&v.ID, &v.NoticeID, &v.UserID, &v.Name, &v.Subject, &v.Body, &v.Channel, &v.Route, &v.State, &v.Reason, &v.Attempts, &v.DueAt, &v.SentAt, &v.ReadAt, &v.ConfirmedAt, &v.DurationMS, &v.CostMicros, &v.ReceiptAt)
		v.Channel, v.DeviceID, _ = strings.Cut(v.Channel, ":")
		return
	})
	return
}

const deliveryChannel = "(CASE WHEN d.channel LIKE 'push:%' THEN 'push' ELSE d.channel END)"

func updateDelivery(c *request, in p.DeliveryAction) (p.Empty, error) {
	id := c.path("id")
	if in.CostMicros < 0 || in.CostMicros > 1e12 {
		return p.Empty{}, bad("cost")
	}
	result, err := mutate(c, nil, id, func(tx *sql.Tx) (p.Empty, error) {
		q := `SELECT d.state,a.sender_id,a.state,a.expires_at,d.reason,d.route,d.attempts FROM kit_message_deliveries d JOIN kit_announcements a ON a.id=d.notice_id
          WHERE d.id=? AND d.channel<>'inbox'`
		var state, sender, notice, reason, route string
		var attempt int
		var expires int64
		if err := tx.QueryRowContext(c.ctx(), q+lockRow(c.s.db), id).Scan(&state, &sender, &notice, &expires, &reason, &route, &attempt); err != nil {
			return p.Empty{}, err
		}
		if !c.session.Owner && sender != c.login.UserID {
			return p.Empty{}, denied
		}
		switch in.Action {
		case "resend":
			if state != "failed" || notice == "recalled" || expires > 0 && expires <= c.now() || reason == "template" {
				return p.Empty{}, conflict
			}
			return p.Empty{}, identity.Updated(tx.ExecContext(c.ctx(), `UPDATE kit_message_deliveries SET state='waiting',due_at=?,reason='manual',generation=generation+1 WHERE id=? AND state='failed'`, c.now(), id))
		case "delivered", "failed":
			if state != "submitted" && state != "unknown" {
				return p.Empty{}, conflict
			}
			return p.Empty{}, c.recordDeliveryReceipt(tx, p.DeliveryReceipt{ID: id, Attempt: attempt, Route: route, State: in.Action, CostMicros: in.CostMicros}, "receipt")
		}
		return p.Empty{}, bad("action")
	})
	if err == nil && in.Action == "resend" {
		c.s.Wake()
	}
	return result, err
}
