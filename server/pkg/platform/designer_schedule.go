package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const designerScheduleSchema = `ALTER TABLE kit_designer_subscriptions ADD COLUMN schedule_json VARCHAR(1024) NOT NULL DEFAULT '';
ALTER TABLE kit_designer_subscriptions ADD COLUMN notice_id VARCHAR(64) NOT NULL DEFAULT '';
ALTER TABLE kit_designer_subscriptions ADD COLUMN retrying INTEGER NOT NULL DEFAULT 0;`

type designerDue struct {
	key, uid, raw string
	settings      p.DesignerSubscription
	next          int64
	retrying      bool
}

func scanDesignSubscription(r scanner) (v designerDue, err error) {
	var minutes int
	if err = r.Scan(&v.key, &v.uid, &minutes, &v.next, &v.raw, &v.retrying); err != nil {
		return
	}
	if v.raw != "" {
		err = json.Unmarshal([]byte(v.raw), &v.settings)
	}
	v.settings.Minutes = minutes
	return
}

const designScheduleSelect = `SELECT doc_key,user_id,minutes_n,next_at,schedule_json,retrying FROM kit_designer_subscriptions`

func designSubscriptions(ctx context.Context, db reader, uid string) (map[string]designerDue, error) {
	items, err := storage.List(ctx, db, designScheduleSelect+" WHERE user_id=?", []any{uid}, scanDesignSubscription)
	if err != nil {
		return nil, err
	}
	out := make(map[string]designerDue, len(items))
	for _, item := range items {
		out[item.key] = item
	}
	return out, nil
}

// 老订阅沿用相对间隔。指定当地时间后按日历排期，夏令时跳过的时刻顺延到下一次有效日期。
func nextDesignDelivery(now int64, in p.DesignerSubscription) (int64, error) {
	if !slices.Contains([]int{60, 1440, 10080}, in.Minutes) {
		return 0, bad("minutes")
	}
	if in.At == "" {
		if in.Timezone != "" || in.Weekday != 0 {
			return 0, bad("at")
		}
		return now + int64(in.Minutes)*60, nil
	}
	if in.Minutes == 60 || in.Minutes == 1440 && in.Weekday != 0 || in.Minutes == 10080 && (in.Weekday < 1 || in.Weekday > 7) {
		return 0, bad("weekday")
	}
	clock, err := time.Parse("15:04", in.At)
	if err != nil || clock.Format("15:04") != in.At {
		return 0, bad("at")
	}
	if in.Timezone == "" || len(in.Timezone) > 64 || in.Timezone == "Local" {
		return 0, bad("timezone")
	}
	loc, err := time.LoadLocation(in.Timezone)
	if err != nil {
		return 0, bad("timezone")
	}
	today := time.Unix(now, 0).In(loc)
	for days := 0; days <= 14; days++ {
		date := today.AddDate(0, 0, days)
		if in.Weekday != 0 && int(date.Weekday()) != in.Weekday%7 {
			continue
		}
		t := time.Date(date.Year(), date.Month(), date.Day(), clock.Hour(), clock.Minute(), 0, 0, loc)
		if t.Unix() > now && t.Day() == date.Day() && t.Hour() == clock.Hour() && t.Minute() == clock.Minute() {
			return t.Unix(), nil
		}
	}
	return 0, bad("at")
}

const designerReminderKey = "designer_ready"

type designerContacts struct {
	template    p.NoticeTemplate
	preferences contactSettings
	channels    []string
}

// 个人偏好、订阅和实际投递共用同一渠道清单。指定短信厂商时，普通正文不能代替已审核的模板。
func (s *Server) designerChannels(ctx context.Context, db reader) (out designerContacts, err error) {
	var personal []string
	for _, k := range s.availableChannels() {
		if k == "email" || k == "sms" || k == "push" {
			personal = append(personal, k)
		}
	}
	if len(personal) == 0 {
		return out, nil
	}
	tmpl, e := latestPublishedTemplate(ctx, db, designerReminderKey)
	if e != nil && e != sql.ErrNoRows {
		return out, e
	}
	// 兼容旧站点同名的自定义模板，只读取格式符合约定的版本。
	if e == nil && tmpl.Key == designerReminderKey && validateNoticeTemplate(tmpl) == nil {
		out.template = tmpl
	}
	for _, k := range personal {
		if k == "sms" {
			plan := announcementPayload{Input: p.AnnouncementInput{Template: out.template.Key, Version: out.template.Version}, Template: out.template}
			if _, ok, err := s.noticeSMS(ctx, db, plan, "sms"); err != nil {
				return out, err
			} else if !ok {
				continue
			}
		}
		out.channels = append(out.channels, k)
	}
	return out, nil
}

// 仅允许发到订阅人已经绑定并允许接收的个人渠道。群机器人和站点 Webhook 不接收个人报表。
func (s *Server) designerReminders(ctx context.Context, db reader, uid string) (out designerContacts, err error) {
	pref, err := noticeContact(ctx, db, uid)
	if err != nil {
		return out, err
	}
	site, err := s.designerChannels(ctx, db)
	if err != nil {
		return out, err
	}
	out.preferences, out.template = pref, site.template
	for _, channel := range site.channels {
		if !pref.allows("designer", channel) {
			continue
		}
		ready := false
		switch channel {
		case "email":
			addr, e := s.noticeEmail(ctx, db, uid)
			if e != nil {
				return out, e
			}
			ready = addr != ""
		case "sms":
			ready = pref.phone != ""
		case "push":
			ready = pref.push != ""
			if !ready {
				err = db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM kit_message_devices WHERE user_id=?)", uid).Scan(&ready)
				if err != nil {
					return out, err
				}
			}
		}
		if ready {
			out.channels = append(out.channels, channel)
		}
	}
	return out, nil
}

// 关闭报表、修改排期或发布新一期时，撤回仍在等候的旧提醒。
func (s *Server) cancelDesignReminders(ctx context.Context, tx *sql.Tx, key, uid string) error {
	if !s.cfg.active["messages"] {
		return nil
	}
	q := `UPDATE kit_message_deliveries SET state='canceled',reason='recalled' WHERE state IN ('waiting','queued') AND notice_id IN
	(SELECT notice_id FROM kit_designer_subscriptions WHERE doc_key=? AND notice_id<>''`
	args := []any{key}
	if uid != "" {
		q += " AND user_id=?"
		args = append(args, uid)
	}
	_, err := tx.ExecContext(ctx, q+")", args...)
	return err
}

func designerSubscribe(c *request, in p.DesignerSubscription) (p.Empty, error) {
	key := c.path("key")
	return mutate(c, nil, key, func(tx *sql.Tx) (p.Empty, error) {
		uid := c.session.User.ID
		if e := c.s.cancelDesignReminders(c.ctx(), tx, key, uid); e != nil {
			return p.Empty{}, e
		}
		if _, e := tx.ExecContext(c.ctx(), "DELETE FROM kit_designer_subscriptions WHERE doc_key=? AND user_id=?", key, uid); e != nil {
			return p.Empty{}, e
		}
		if in.Minutes == 0 {
			return p.Empty{}, nil
		}
		d, e := readDesign(c.ctx(), tx, key)
		if e != nil {
			return p.Empty{}, e
		}
		if !c.canSubscribeDesign(d) {
			return p.Empty{}, denied
		}
		next, e := nextDesignDelivery(c.now(), in)
		if e != nil {
			return p.Empty{}, e
		}
		if len(in.Reminders) > 0 {
			options, err := c.s.designerReminders(c.ctx(), tx, uid)
			if err != nil {
				return p.Empty{}, err
			}
			if !validNoticeChannels(in.Reminders, options.channels) {
				return p.Empty{}, bad("reminders")
			}
		}
		_, e = tx.ExecContext(c.ctx(), "INSERT INTO kit_designer_subscriptions(doc_key,user_id,minutes_n,next_at,schedule_json) VALUES(?,?,?,?,?)", key, uid, in.Minutes, next, encoded(in))
		return p.Empty{}, e
	})
}

func runDesigner(ctx context.Context, s *Server) {
	if !s.cfg.active["messages"] {
		return
	}
	rows, err := storage.List(ctx, s.db, designScheduleSelect+" WHERE next_at<=? ORDER BY next_at,doc_key,user_id LIMIT 8", []any{s.now()}, scanDesignSubscription)
	if err != nil {
		return
	}
	for _, v := range rows {
		if ctx.Err() != nil {
			return
		}
		s.sendDesigner(ctx, v)
	}
}

// 按订阅人的当前权限生成，只向本人的站内收件箱写入统计摘要，链接打开时重新查数。
func (s *Server) scheduledReader(ctx context.Context, db reader, uid string) (*request, error) {
	var owner bool
	if e := db.QueryRowContext(ctx, "SELECT phone_key=? FROM users WHERE id=? AND disabled=0", s.auth.OwnerKey(), uid).Scan(&owner); e != nil {
		return nil, e
	}
	actor, e := s.policy.Load(ctx, db, identity.Session{UserID: uid, Owner: owner})
	if e != nil {
		return nil, e
	}
	actor, _, e = s.resolveRoles(ctx, db, actor)
	if e != nil {
		return nil, e
	}
	return &request{s: s, background: true, actor: actor, session: p.Session{User: actor.User, Role: actor.Role, Owner: owner}, r: (&http.Request{}).WithContext(ctx)}, nil
}

// 外部消息仅告知收件箱有新内容，不含报表名、客户数据和统计值。
func (s *Server) issueDesignReminder(ctx context.Context, tx *sql.Tx, v designerDue, until int64) (string, error) {
	if len(v.settings.Reminders) == 0 {
		return "", nil
	}
	options, err := s.designerReminders(ctx, tx, v.uid)
	if err != nil {
		return "", err
	}
	var channels []string
	for _, k := range options.channels {
		if slices.Contains(v.settings.Reminders, k) {
			channels = append(channels, k)
		}
	}
	if len(channels) == 0 {
		return "", nil
	}
	n := p.AnnouncementInput{
		EventID: "report-" + identity.Digest(encoded([]any{v.key, v.uid, v.next, v.raw})),
		Kind:    "designer", Audience: "self", Channels: channels, ExpiresAt: until,
		Subject: "报表已更新", Body: "你订阅的报表已生成，请登录后前往收件箱查看。",
	}
	if options.preferences.Language == "en-US" {
		n.Subject, n.Body = "Report ready", "A scheduled report is available. Sign in and open your inbox to view it."
	}
	if options.template.Version > 0 {
		n.Template, n.Version = options.template.Key, options.template.Version
		n.Subject, n.Body = "", ""
	}
	msg, err := s.issueAnnouncement(ctx, tx, nil, v.uid, identity.ID(), n)
	return msg.ID, err
}

func (s *Server) sendDesigner(ctx context.Context, v designerDue) {
	c, e := s.scheduledReader(ctx, s.db, v.uid)
	d, readErr := readDesign(ctx, s.db, v.key)
	if e != nil || readErr != nil || !c.canSubscribeDesign(d) {
		if e == nil && readErr == nil || e == identity.ErrExpired || e == sql.ErrNoRows || readErr == sql.ErrNoRows {
			_ = storage.Write(ctx, s.db, func(tx *sql.Tx) error {
				if err := s.lockSystem(ctx, tx); err != nil {
					return err
				}
				if err := s.cancelDesignReminders(ctx, tx, v.key, v.uid); err != nil {
					return err
				}
				return identity.Updated(tx.ExecContext(ctx, "DELETE FROM kit_designer_subscriptions WHERE doc_key=? AND user_id=? AND next_at=? AND schedule_json=?", v.key, v.uid, v.next, v.raw))
			})
		} else {
			s.retryDesigner(ctx, v)
		}
		return
	}
	report, e := c.designReport(d.live, false)
	if e != nil {
		s.retryDesigner(ctx, v)
		return
	}
	var parts []string
	for i, sr := range report.Charts {
		if d.live.Charts[i].Kind == "note" {
			continue
		}
		value := fmt.Sprintf("%d 条，%d 组", sr.Total, len(sr.Points))
		if d.live.Charts[i].Kind == "metric" && len(sr.Points) == 1 {
			value = strconv.FormatFloat(sr.Points[0].Value, 'f', -1, 64)
		}
		parts = append(parts, d.live.Charts[i].Title+" · "+value)
	}
	err := storage.Write(ctx, s.db, func(tx *sql.Tx) error {
		if err := s.lockSystem(ctx, tx); err != nil {
			return err
		}
		live, e := readDesign(ctx, tx, v.key)
		if e != nil {
			return e
		}
		current, e := s.scheduledReader(ctx, tx, v.uid)
		if e != nil {
			return e
		}
		if !current.canSubscribeDesign(live) || d.live.Version != live.live.Version || current.session.User.Revision != c.session.User.Revision || encoded(c.actor.Role) != encoded(current.actor.Role) || encoded(c.actor.Fields()) != encoded(current.actor.Fields()) {
			return conflict
		}
		for _, chart := range live.live.Charts {
			if key, ok := strings.CutPrefix(chart.Source, "generated:"); ok {
				_, _, prior, err := c.designReporter(key)
				if err != nil {
					return err
				}
				_, _, after, err := current.designReporter(key)
				if err != nil || prior != after {
					return conflict
				}
			}
		}
		next, err := nextDesignDelivery(s.now(), v.settings)
		if err != nil {
			return err
		}
		if err = s.cancelDesignReminders(ctx, tx, v.key, v.uid); err != nil {
			return err
		}
		notice, err := s.issueDesignReminder(ctx, tx, v, next)
		if err != nil {
			return err
		}
		if err = revisionUpdated(tx.ExecContext(ctx, `UPDATE kit_designer_subscriptions SET next_at=?,notice_id=?,retrying=0
			WHERE doc_key=? AND user_id=? AND next_at=? AND minutes_n=? AND schedule_json=?`,
			next, notice, v.key, v.uid, v.next, v.settings.Minutes, v.raw)); err != nil {
			return err
		}
		if e = s.inbox(ctx, tx, v.uid, "designer", d.live.Title, strings.Join(parts, "\n"), "/designer?id="+v.key); e != nil {
			return e
		}
		return identity.Audit(ctx, tx, v.uid, "DesignerDelivery", v.key, identity.ID(), s.now())
	})
	if err != nil {
		s.retryDesigner(ctx, v)
	}
}

// 异常来源延后重试，以免持续占用本轮调度名额。
func (s *Server) retryDesigner(ctx context.Context, v designerDue) {
	_, _ = s.db.ExecContext(ctx, `UPDATE kit_designer_subscriptions SET next_at=?,retrying=1
		WHERE doc_key=? AND user_id=? AND next_at=? AND schedule_json=?`, s.now()+900, v.key, v.uid, v.next, v.raw)
}
