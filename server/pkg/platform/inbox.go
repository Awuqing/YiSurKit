package platform

import (
	"context"
	"database/sql"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func init() {
	registerModule(moduleSpec{Key: "messages", Title: "消息中心", Description: "管理通知模板、发送渠道和投递结果", Permissions: []p.Permission{{Key: "messages.send", Name: "发送通知", Global: true}}, Menus: []p.Menu{moduleMenu("messages", "kit_business", "消息中心", "Inbox", "session", 80)},
		Routes: []route{
			endpoint("Inbox", "GET", "/inbox", "session", "我的收件箱", listInbox),
			endpoint("MarkNotice", "PUT", "/inbox/{id}", "session", "标记、确认或移除通知", markNotice),
			endpoint("NoticeCount", "GET", "/inbox/count", "session", "未读消息数", noticeCount),
			endpoint("NoticePreferences", "GET", "/inbox/settings", "session", "通知偏好与可用渠道", getNoticePreferences),
			endpoint("SaveNoticePreferences", "PUT", "/inbox/settings", "session", "设置通知渠道与免打扰时段", saveNoticePreferences),
			endpoint("RegisterPushDevice", "POST", "/inbox/devices", "session", "绑定或更新推送设备", registerPushDevice),
			endpoint("RevokePushDevice", "DELETE", "/inbox/devices/{id}", "session", "停止向当前账号的指定设备推送", revokePushDevice),
			endpoint("NoticeChannels", "GET", "/messages/channels", "messages.send", "查看可用主备投递路由和回执能力", noticeChannelsInfo),
			endpoint("ListSMSMappings", "GET", "/messages/sms", "owner", "查看短信模板版本映射", listSMSMappings),
			endpoint("SaveSMSMapping", "POST", "/messages/sms", "owner", "绑定短信签名与供应商模板", saveSMSMapping),
			endpoint("NoticeCatalog", "GET", "/messages/templates/published", "messages.send", "搜索各模板最新发布版本", noticeCatalog),
			endpoint("NoticeTemplates", "GET", "/messages/templates", "messages.send", "查询通知模板版本", listNoticeTemplates),
			endpoint("NoticeTemplateVersions", "GET", "/messages/templates/{key}/versions", "messages.send", "查询指定模板的草稿和已发布版本", noticeTemplateVersions),
			endpoint("SaveNoticeTemplate", "POST", "/messages/templates", "messages.send", "保存草稿或发布通知模板", saveNoticeTemplate),
			endpoint("PreviewNotice", "POST", "/messages/preview", "messages.send", "校验通知变量并预览", previewNotice),
			endpoint("TestNotice", "POST", "/messages/templates/test", "messages.send", "向本人试发当前模板并跟踪投递", testNotice),
			endpoint("PublishNotice", "POST", "/messages", "messages.send", "发布或定时发送通知", publishNotice),
			endpoint("Announcements", "GET", "/messages", "messages.send", "公告与阅读确认统计", listAnnouncements),
			endpoint("RecallNotice", "DELETE", "/messages/{id}", "messages.send", "撤回公告并停止后续投递", recallNotice),
			endpoint("NoticeDeliveries", "GET", "/messages/deliveries", "messages.send", "投递记录与统计", listNoticeDeliveries),
			endpoint("UpdateDelivery", "PUT", "/messages/deliveries/{id}", "messages.send", "记录真实回执或手工补发", updateDelivery),
			endpoint("ReceiveDeliveryReceipt", "POST", "/messages/receipts", "public", "核验并登记渠道签名回执", receiveDeliveryReceipt),
		},
		Setup: setupMessages, Worker: processMessages, Stop: stopMessages})
}

const inboxSchema = `CREATE TABLE kit_inbox(
 id VARCHAR(64) PRIMARY KEY,user_id VARCHAR(128) NOT NULL,kind VARCHAR(64) NOT NULL,
 subject VARCHAR(255) NOT NULL,body TEXT NOT NULL,target VARCHAR(255) NOT NULL,
 created_at BIGINT NOT NULL,read_at BIGINT NOT NULL DEFAULT 0,confirmed_at BIGINT NOT NULL DEFAULT 0,
 archived INTEGER NOT NULL DEFAULT 0,priority INTEGER NOT NULL DEFAULT 0,notice_id VARCHAR(64) NOT NULL DEFAULT '',
 FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE
);
CREATE INDEX kit_inbox_user ON kit_inbox(user_id,archived,created_at);
CREATE INDEX kit_inbox_unread ON kit_inbox(user_id,archived,read_at);`

func (s *Server) inbox(ctx context.Context, tx *sql.Tx, userID, kind, subject, body, target string) error {
	if !s.cfg.active["messages"] {
		return nil
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO kit_inbox(id,user_id,kind,subject,body,target,created_at) VALUES(?,?,?,?,?,?,?)", identity.ID(), userID, kind, subject, body, target, s.now())
	return err
}

const activeInbox = "created_at<=? AND (expires_at=0 OR expires_at>?)"

func listInbox(c *request, in p.InboxQuery) (out p.Notices, err error) {
	q := "SELECT id,kind,subject,body,target,created_at,read_at,confirmed_at,priority,pinned,needs_confirm,expires_at FROM kit_inbox WHERE user_id=? AND archived=? AND " + activeInbox
	args := []any{c.login.UserID, in.Archived, c.now(), c.now()}
	if in.Unread {
		q += " AND read_at=0"
	}
	if in.Kind != "" {
		q += " AND kind=?"
		args = append(args, in.Kind)
	}
	if word := strings.TrimSpace(in.Word); word != "" {
		q += " AND (replace(subject,?,'')<>subject OR replace(body,?,'')<>body)"
		args = append(args, word, word)
	}
	out.Items, out.Total, err = page(c, in.Page, q+" ORDER BY pinned DESC,priority DESC,created_at DESC,id", args, func(row scanner) (v p.Notice, e error) {
		e = row.Scan(&v.ID, &v.Kind, &v.Subject, &v.Body, &v.Target, &v.CreatedAt, &v.ReadAt, &v.ConfirmedAt, &v.Priority, &v.Pinned, &v.Confirm, &v.ExpiresAt)
		return
	})
	return
}
func noticeCount(c *request, _ p.Empty) (out p.NoticeCount, err error) {
	err = c.s.db.QueryRowContext(c.ctx(), "SELECT COUNT(*) FROM kit_inbox WHERE user_id=? AND read_at=0 AND archived=0 AND "+activeInbox, c.login.UserID, c.now(), c.now()).Scan(&out.Unread)
	return
}
func markNotice(c *request, in p.NoticeAction) (p.Empty, error) {
	id := c.path("id")
	return mutate(c, in, id, func(tx *sql.Tx) (p.Empty, error) {
		var q string
		var args []any
		switch in.Action {
		case "read", "confirm":
			q = "read_at=CASE WHEN read_at=0 THEN ? ELSE read_at END"
			args = append(args, c.now())
			if in.Action == "confirm" {
				q += ",confirmed_at=CASE WHEN confirmed_at=0 THEN ? ELSE confirmed_at END"
				args = append(args, c.now())
			}
		case "archive":
			q = "archived=1"
		case "restore":
			q = "archived=0"
		case "unread":
			q = "read_at=0"
		default:
			return p.Empty{}, bad("action")
		}
		q = "UPDATE kit_inbox SET " + q + " WHERE user_id=? AND " + activeInbox
		args = append(args, c.login.UserID, c.now(), c.now())
		if id == "batch" {
			if len(in.IDs) == 0 || len(in.IDs) > 200 || in.Action == "confirm" {
				return p.Empty{}, bad("action")
			}
			q += " AND id IN (" + strings.TrimSuffix(strings.Repeat("?,", len(in.IDs)), ",") + ")"
			for _, selected := range in.IDs {
				if len(selected) > 64 {
					return p.Empty{}, bad("action")
				}
				args = append(args, selected)
			}
		} else if len(in.IDs) > 0 {
			return p.Empty{}, bad("action")
		} else if id != "all" {
			q += " AND id=?"
			args = append(args, id)
		} else if in.Action != "read" {
			return p.Empty{}, bad("action")
		}
		if id == "all" {
			q += " AND archived=0"
		}
		if in.Action == "archive" {
			q += " AND (needs_confirm=0 OR confirmed_at>0)"
		}
		if in.Action == "unread" {
			q += " AND confirmed_at=0"
		}
		result, err := tx.ExecContext(c.ctx(), q, args...)
		if err == nil && id != "batch" && id != "all" {
			if changes, _ := result.RowsAffected(); changes != 1 {
				return p.Empty{}, fail(409, "notice_action", "消息已过期或需先确认")
			}
		}
		return p.Empty{}, err
	})
}
