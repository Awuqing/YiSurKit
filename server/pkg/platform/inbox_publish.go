package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

var messageTarget = regexp.MustCompile(`^/[A-Za-z][A-Za-z0-9_-]*(/[A-Za-z0-9_-]+)*(\?(id|alert|incident)=[A-Za-z0-9_-][A-Za-z0-9_.-]{0,127})?$`)

type announcementPayload struct {
	SMSRevisions   map[string]int64 `json:"smsRevisions,omitempty"`
	SampleLanguage string           `json:"sampleLanguage,omitempty"`
	Input          p.AnnouncementInput
	Template       p.NoticeTemplate
	Attachment     p.File
}

const announcementSelect = `SELECT a.id,a.kind,a.title,a.audience,a.channels,a.state,a.next_at,a.created_at,a.merged,
 (SELECT COUNT(*) FROM kit_inbox i WHERE i.notice_id=a.id AND i.created_at<=?),
 (SELECT COUNT(*) FROM kit_inbox i WHERE i.notice_id=a.id AND i.read_at>0),
 (SELECT COUNT(*) FROM kit_inbox i WHERE i.notice_id=a.id AND i.confirmed_at>0),
 (SELECT COUNT(*) FROM kit_inbox i WHERE i.notice_id=a.id AND i.needs_confirm=1 AND i.confirmed_at=0 AND i.created_at<=?)
 FROM kit_announcements a WHERE 1=1`

func scanAnnouncement(row scanner) (v p.Announcement, err error) {
	var channels string
	err = row.Scan(&v.ID, &v.Kind, &v.Subject, &v.Audience, &channels, &v.State, &v.NextAt, &v.CreatedAt, &v.Merged, &v.Sent, &v.Read, &v.Confirmed, &v.Unconfirmed)
	v.Channels = strings.Split(channels, ",")
	return
}
func listAnnouncements(c *request, in p.Page) (out p.Announcements, err error) {
	q, args := announcementSelect, []any{c.now(), c.now()}
	if !c.session.Owner {
		q += " AND a.sender_id=?"
		args = append(args, c.login.UserID)
	}
	out.Items, out.Total, err = page(c, in, q+" ORDER BY a.created_at DESC,a.id", args, scanAnnouncement)
	return
}

func latestPublishedTemplate(ctx context.Context, db reader, key string) (v p.NoticeTemplate, err error) {
	var data string
	if err = db.QueryRowContext(ctx, "SELECT payload FROM kit_message_templates WHERE template_key=? AND published=1 ORDER BY version_no DESC LIMIT 1", key).Scan(&data); err != nil {
		return v, err
	}
	err = json.Unmarshal([]byte(data), &v)
	return v, err
}

func (s *Server) prepareAnnouncement(ctx context.Context, tx *sql.Tx, c *request, in p.AnnouncementInput) (v announcementPayload, err error) {
	if in.DelaySeconds < 0 || in.DelaySeconds > 366*86400 || in.DelaySeconds > 0 && in.SendAt != 0 || !validNoticeChannels(in.PreferBackup, []string{"email", "sms"}) {
		return v, bad("delivery")
	}
	if in.DelaySeconds > 0 {
		in.SendAt = s.now() + int64(in.DelaySeconds)
	}
	for _, k := range in.PreferBackup {
		if !slices.Contains(in.Channels, k) || s.cfg.Senders[k+"_backup"] == nil {
			return v, bad("preferBackup")
		}
	}
	if !validKey(in.Kind) || in.Kind == "security" || len(in.Target) > 255 || in.Target != "" && !messageTarget.MatchString(in.Target) || in.Priority < 0 || in.Priority > 2 ||
		len(in.Channels) == 0 || !validNoticeChannels(in.Channels, s.availableChannels()) ||
		(in.Confirm || in.Pinned) && !slices.Contains(in.Channels, "inbox") || in.SendAt < 0 || in.ExpiresAt < 0 ||
		in.Repeat < 0 || in.Repeat > 365 || in.Interval < 0 || in.Interval > 31536000 || (in.Repeat == 0) != (in.Interval == 0) || in.Repeat > 0 && in.Interval < 60 ||
		in.SendAt > s.now()+366*86400 || in.ExpiresAt != 0 && in.ExpiresAt <= max(s.now(), in.SendAt) ||
		in.AlertKey != "" && !validKey(in.AlertKey) || in.SuppressSeconds < 0 || in.SuppressSeconds > 86400 || in.AlertKey == "" && (in.SuppressSeconds > 0 || in.Recovered) ||
		(in.HTML || in.Attachment != "") && !slices.Contains(in.Channels, "email") {
		return v, bad("message")
	}
	switch in.Audience {
	case "all", "self":
		if len(in.Recipients) > 0 {
			return v, bad("recipients")
		}
	case "user", "group", "unit", "role":
		if in.Audience == "group" && !s.cfg.active["organization"] || len(in.Recipients) == 0 || len(in.Recipients) > 200 {
			return v, bad("recipients")
		}
		for _, id := range in.Recipients {
			if !textOK(id, 128) {
				return v, bad("recipients")
			}
		}
		slices.Sort(in.Recipients)
		in.Recipients = slices.Compact(in.Recipients)
	default:
		return v, bad("audience")
	}
	if in.Attachment != "" {
		if c == nil || !c.allowed("files") {
			return v, denied
		}
		q, args := c.fileView()
		v.Attachment, err = c.scanFile(tx.QueryRowContext(ctx, q+" AND f.owner=? AND f.id=?", append(args, c.login.UserID, in.Attachment)...))
		if err != nil {
			return v, err
		}
		if v.Attachment.Size > 2<<20 {
			return v, bad("file")
		}
	}
	if in.Template != "" {
		if !validKey(in.Template) || in.Subject != "" || in.Body != "" {
			return v, bad("template")
		}
		v.Template, err = latestPublishedTemplate(ctx, tx, in.Template)
		if err != nil {
			return v, err
		}
		if v.Template.Kind != in.Kind || in.Version != v.Template.Version {
			return v, conflict
		}
		in.Subject = v.Template.Subject
		if slices.Contains(in.Channels, "sms") {
			v.SMSRevisions = map[string]int64{"sms": 0, "sms_backup": 0}
			for _, route := range []string{"sms", "sms_backup"} {
				row, e := scanMapping(tx.QueryRowContext(ctx, mappingQuery+mappingMatch, route, in.Template, in.Version))
				if e != nil && !errors.Is(e, sql.ErrNoRows) {
					return v, e
				}
				v.SMSRevisions[route] = row.Revision
			}
		}
	} else {
		v.Template = p.NoticeTemplate{Key: "direct", Kind: in.Kind, Subject: in.Subject, Body: in.Body}
		if err = validateNoticeTemplate(v.Template); err != nil {
			return v, err
		}
	}
	for _, lang := range []string{"zh-CN", "en-US"} {
		for _, k := range in.Channels {
			if _, err = renderNotice(v.Template, in.Values, k, lang, "用户"); err != nil {
				return v, err
			}
		}
	}
	v.Input = in
	if len(encoded(v)) > 62000 {
		return v, bad("message")
	}
	return v, nil
}

func publishNotice(c *request, in p.AnnouncementInput) (p.Announcement, error) {
	uid := c.login.UserID
	if err := c.limit("messages:send:"+uid, 30, 60); err != nil {
		return p.Announcement{}, err
	}
	id := identity.ID()
	result, err := mutate(c, nil, id, func(tx *sql.Tx) (p.Announcement, error) {
		return c.s.issueAnnouncement(c.ctx(), tx, c, uid, id, in)
	})
	if err == nil {
		c.s.Wake()
	}
	return result, err
}

// 内部告警复用队列及用户偏好，和业务状态在同一事务提交。
func (s *Server) announceAlert(ctx context.Context, tx *sql.Tx, sender string, in p.AnnouncementInput) error {
	if !s.cfg.active["messages"] {
		return nil
	}
	if in.Kind != "alert" || in.Audience != "user" || in.Attachment != "" || in.Template != "" || !textOK(sender, 128) {
		return bad("alert")
	}
	_, err := s.issueAnnouncement(ctx, tx, nil, sender, identity.ID(), in)
	return err
}

func (s *Server) issueAnnouncement(ctx context.Context, tx *sql.Tx, c *request, uid, id string, in p.AnnouncementInput) (p.Announcement, error) {
	return s.issueMessage(ctx, tx, c, uid, id, in, nil)
}

func (s *Server) issueMessage(ctx context.Context, tx *sql.Tx, c *request, uid, id string, in p.AnnouncementInput, sample *p.NoticeTest) (p.Announcement, error) {
	if len(in.EventID) < 8 || !textOK(in.EventID, 128) {
		return p.Announcement{}, bad("eventId")
	}

	hash := identity.Digest(encoded(in))
	if sample != nil {
		hash = identity.Digest("sample:" + encoded(sample))
	}

	load := func(id string) (p.Announcement, error) {
		return scanAnnouncement(tx.QueryRowContext(ctx, announcementSelect+" AND a.id=?", s.now(), s.now(), id))
	}
	var prev, checksum string
	err := tx.QueryRowContext(ctx, "SELECT notice_id,content_hash FROM kit_message_events WHERE sender_id=? AND event_key=?", uid, in.EventID).Scan(&prev, &checksum)
	if err == nil {
		if checksum != hash {
			return p.Announcement{}, conflict
		}
		return load(prev)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return p.Announcement{}, err
	}
	var payload announcementPayload
	if sample != nil {
		// 试发使用当前草稿快照，只能发送给调用人，后续仍经过偏好、限频和队列。
		payload = announcementPayload{Input: in, Template: sample.Template, SampleLanguage: sample.Language}
		if len(encoded(payload)) > 62000 {
			return p.Announcement{}, bad("template")
		}
	} else {
		payload, err = s.prepareAnnouncement(ctx, tx, c, in)
		if err != nil {
			return p.Announcement{}, err
		}
	}
	in = payload.Input
	now := s.now()
	alert := ""
	if in.AlertKey != "" {
		alert = identity.Digest(encoded([]any{in.Kind, in.Audience, in.Recipients, in.Channels, in.AlertKey}))
		if in.Recovered {
			if _, err = tx.ExecContext(ctx, "UPDATE kit_announcements SET closed=1 WHERE sender_id=? AND alert_key=?", uid, alert); err != nil {
				return p.Announcement{}, err
			}
		} else if in.SuppressSeconds > 0 {
			err = tx.QueryRowContext(ctx, `SELECT id FROM kit_announcements WHERE sender_id=? AND alert_key=? AND created_at>? AND closed=0
             AND state NOT IN ('recalled','expired') AND (expires_at=0 OR expires_at>?) ORDER BY created_at DESC LIMIT 1`, uid, alert, now-int64(in.SuppressSeconds), now).Scan(&prev)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return p.Announcement{}, err
			}
		}
	}
	if prev != "" {
		id = prev
		_, err = tx.ExecContext(ctx, "UPDATE kit_announcements SET merged=merged+1 WHERE id=?", id)
	} else {
		_, err = tx.ExecContext(ctx, `INSERT INTO kit_announcements(id,sender_id,kind,title,audience,channels,created_at,next_at,expires_at,state,
        occurrence,last_id,payload,alert_key,merged,closed) VALUES(?,?,?,?,?,?,?,?,?,'scheduled',1,'',?,?,0,?)`,
			id, uid, in.Kind, in.Subject, in.Audience, strings.Join(in.Channels, ","), now, max(now, in.SendAt), in.ExpiresAt, encoded(payload), alert, in.Recovered)
		if err == nil && in.SendAt <= now {
			err = s.expandNotice(ctx, tx, id)
		}
	}
	if err != nil {
		return p.Announcement{}, err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO kit_message_events(sender_id,event_key,content_hash,notice_id) VALUES (?,?,?,?)", uid, in.EventID, hash, id); err != nil {
		return p.Announcement{}, err
	}
	return load(id)
}
func recallNotice(c *request, _ p.Empty) (p.Empty, error) {
	id := c.path("id")
	return mutate(c, nil, id, func(tx *sql.Tx) (p.Empty, error) {
		q, args := "UPDATE kit_announcements SET state='recalled',closed=1,next_at=0 WHERE id=? AND state<>'recalled'", []any{id}
		if !c.session.Owner {
			q += " AND sender_id=?"
			args = append(args, c.login.UserID)
		}
		if err := identity.Updated(tx.ExecContext(c.ctx(), q, args...)); err != nil {
			return p.Empty{}, err
		}
		if _, err := tx.ExecContext(c.ctx(), "UPDATE kit_inbox SET expires_at=? WHERE notice_id=?", c.now(), id); err != nil {
			return p.Empty{}, err
		}
		_, err := tx.ExecContext(c.ctx(), "UPDATE kit_message_deliveries SET state='canceled',reason='recalled' WHERE notice_id=? AND state IN ('waiting','queued')", id)
		return p.Empty{}, err
	})
}

type noticeRecipient struct{ uid, name string }

func (s *Server) recipients(ctx context.Context, tx *sql.Tx, in p.AnnouncementInput, sender, last string) ([]noticeRecipient, error) {
	q, args := `SELECT id,name FROM kit_accounts WHERE disabled=0 AND id>?`, []any{last}
	if in.Audience == "self" {
		q += " AND id=?"
		args = append(args, sender)
	}
	if len(in.Recipients) > 0 {
		values := strings.TrimSuffix(strings.Repeat("?,", len(in.Recipients)), ",")
		switch in.Audience {
		case "user":
			q += " AND id IN (" + values + ")"
		case "role":
			q += ` AND "role" IN (` + values + ")"
		case "unit":
			q += " AND unit IN (" + values + ")"
		case "group":
			if !s.cfg.active["organization"] {
				return []noticeRecipient{}, nil
			}
			q += ` AND id IN (SELECT m.user_id FROM kit_team_members m JOIN kit_teams t ON t.team_key=m.team_key WHERE t.enabled=1 AND m.team_key IN (` + values + "))"
		}
		for _, id := range in.Recipients {
			args = append(args, id)
		}
	}
	return storage.List(ctx, tx, q+" ORDER BY id LIMIT 51", args, func(row scanner) (v noticeRecipient, err error) { err = row.Scan(&v.uid, &v.name); return })
}
