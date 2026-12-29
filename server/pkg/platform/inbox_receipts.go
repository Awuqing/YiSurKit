package platform

import (
	"crypto/hmac"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const receiptSchema = `CREATE TABLE kit_message_receipts(
 delivery_id VARCHAR(64) NOT NULL,attempt INTEGER NOT NULL,route VARCHAR(64) NOT NULL,
 state VARCHAR(16) NOT NULL,source VARCHAR(16) NOT NULL,cost_micros BIGINT NOT NULL,received_at BIGINT NOT NULL,
 PRIMARY KEY(delivery_id,attempt),FOREIGN KEY(delivery_id) REFERENCES kit_message_deliveries(id)
);`

func (s *Server) messageReceiptKeys() (map[string][]byte, error) {
	keys := map[string][]byte{}
	for _, channel := range noticeChannels[1:] {
		for _, route := range []string{channel, channel + "_backup"} {
			value := s.env("NOTIFY_" + strings.ToUpper(route) + "_RECEIPT_KEY")
			if value == "" {
				continue
			}
			if len(value) < 32 || strings.TrimSpace(value) != value {
				return nil, errors.New("通知回执密钥至少 32 字节且不能含首尾空白")
			}
			keys[route] = []byte(value)
		}
	}
	return keys, nil
}

func receiptSignature(in p.DeliveryReceipt, key []byte) string {
	return identity.MAC(key, fmt.Sprintf("kit.notice.v1\n%s\n%s\n%d\n%s\n%d\n%d", in.ID, in.Route, in.Attempt, in.State, in.CostMicros, in.Timestamp))
}

func receiveDeliveryReceipt(c *request, in p.DeliveryReceipt) (p.Empty, error) {
	now := c.now()
	key := c.s.messages().receiptKeys[in.Route]
	if len(key) == 0 || len(in.Signature) != 43 || len(in.ID) != 22 || strings.ContainsAny(in.ID, "\x00\r\n") || in.Timestamp < now-300 || in.Timestamp > now+300 ||
		in.Attempt < 1 || in.Attempt > 1e9 || (in.State != "delivered" && in.State != "failed") || in.CostMicros < 0 || in.CostMicros > 1e12 ||
		!hmac.Equal([]byte(receiptSignature(in, key)), []byte(in.Signature)) {
		return p.Empty{}, denied
	}
	err := storage.Write(c.ctx(), c.s.db, func(tx *sql.Tx) error {
		var state, route string
		var attempt int
		err := tx.QueryRowContext(c.ctx(), "SELECT state,route,attempts FROM kit_message_deliveries WHERE id=?"+lockRow(c.s.db), in.ID).Scan(&state, &route, &attempt)
		if errors.Is(err, sql.ErrNoRows) {
			return conflict
		}
		if err != nil {
			return err
		}
		// 只核对已持久化的提交结果。渠道回传过早时需稍后重试。
		if route != in.Route || attempt != in.Attempt {
			return conflict
		}
		if state != "submitted" && state != "unknown" {
			var exists bool
			if err = tx.QueryRowContext(c.ctx(), "SELECT EXISTS(SELECT 1 FROM kit_message_receipts WHERE delivery_id=? AND attempt=? AND source='relay' AND state=? AND cost_micros=?)", in.ID, attempt, in.State, in.CostMicros).Scan(&exists); err != nil {
				return err
			}
			if exists {
				return nil
			}
			return conflict
		}
		return c.recordDeliveryReceipt(tx, in, "relay")
	})
	return p.Empty{}, err
}

func (c *request) recordDeliveryReceipt(tx *sql.Tx, in p.DeliveryReceipt, source string) error {
	if err := identity.Updated(tx.ExecContext(c.ctx(), "UPDATE kit_message_deliveries SET state=?,reason=?,cost_micros=cost_micros+? WHERE id=? AND state IN ('submitted','unknown') AND attempts=? AND route=?", in.State, source, in.CostMicros, in.ID, in.Attempt, in.Route)); err != nil {
		return err
	}
	_, err := tx.ExecContext(c.ctx(), "INSERT INTO kit_message_receipts(delivery_id,attempt,route,state,source,cost_micros,received_at) VALUES(?,?,?,?,?,?,?)", in.ID, in.Attempt, in.Route, in.State, source, in.CostMicros, c.now())
	return err
}
