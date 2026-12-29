package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/Awuqing/YiSurKit/server/pkg/federation"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

var noticeChannels = []string{"inbox", "email", "sms", "push", "webhook", "dingtalk", "feishu", "wecom"}

func (s *Server) availableChannels() []string {
	active := []string{"inbox"}
	for _, k := range noticeChannels[1:] {
		if s.cfg.Senders[k] != nil && (k != "email" || s.cfg.active["federation"]) {
			active = append(active, k)
		}
	}
	return active
}

type contactSettings struct {
	p.NoticeSettings
	phone, push, pushKey string
}

func noticeContact(ctx context.Context, db reader, uid string) (out contactSettings, err error) {
	var data string
	err = db.QueryRowContext(ctx, "SELECT preferences,phone_box,push_box,push_key FROM kit_message_settings WHERE user_id=?", uid).Scan(&data, &out.phone, &out.push, &out.pushKey)
	if errors.Is(err, sql.ErrNoRows) {
		out.NoticeSettings = p.NoticeSettings{Language: "zh-CN", Timezone: "Asia/Shanghai", Rules: []p.NoticeRule{{Kind: "*", Channels: []string{"inbox"}}}}
		return out, nil
	}
	if err == nil {
		err = json.Unmarshal([]byte(data), &out.NoticeSettings)
	}
	return
}
func (s *Server) noticeEmail(ctx context.Context, db reader, uid string) (address string, err error) {
	if !s.cfg.active["federation"] {
		return "", nil
	}
	err = db.QueryRowContext(ctx, "SELECT address FROM kit_fed_emails WHERE user_id=?", uid).Scan(&address)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return
}
func (c *request) preferenceResult(db reader, v contactSettings) (p.NoticePreferences, error) {
	devices, err := userPushDevices(c.ctx(), db, c.login.UserID)
	if err != nil {
		return p.NoticePreferences{}, err
	}
	email, err := c.s.noticeEmail(c.ctx(), db, c.login.UserID)
	out := p.NoticePreferences{Devices: devices, Settings: v.NoticeSettings, Available: c.s.availableChannels(), PhoneReady: v.phone != "", PushReady: v.push != "", MailReady: email != ""}
	if err == nil && c.s.cfg.active["designer"] && c.canEnterModule("designer") {
		site, e := c.s.designerChannels(c.ctx(), db)
		if e != nil {
			return p.NoticePreferences{}, e
		}
		out.ReportChannels = site.channels
	}
	return out, err
}
func getNoticePreferences(c *request, _ p.Empty) (p.NoticePreferences, error) {
	v, err := noticeContact(c.ctx(), c.s.db, c.login.UserID)
	if err != nil {
		return p.NoticePreferences{}, err
	}
	return c.preferenceResult(c.s.db, v)
}
func (s *Server) contactKeys() (*federation.Keys, error) {
	return federation.NewKeys(s.auth.Secret, "notification contacts")
}

func validNoticeChannels(channels, available []string) bool {
	seen := map[string]bool{}
	for _, channel := range channels {
		if seen[channel] || !slices.Contains(available, channel) {
			return false
		}
		seen[channel] = true
	}
	return true
}
func saveNoticePreferences(c *request, in p.NoticeSettings) (p.NoticePreferences, error) {
	if in.Language != "zh-CN" && in.Language != "en-US" || len(in.Timezone) > 64 || in.Timezone == "" || in.Timezone == "Local" || len(in.Rules) > 32 || len(in.PushToken) > 1024 || in.PushToken != "" && (!textOK(in.PushToken, 1024) || in.ClearPush) || in.Phone != "" && in.ClearPhone {
		return p.NoticePreferences{}, bad("settings")
	}
	if _, err := time.LoadLocation(in.Timezone); err != nil {
		return p.NoticePreferences{}, bad("timezone")
	}
	if in.QuietStart != "" || in.QuietEnd != "" {
		for _, v := range []string{in.QuietStart, in.QuietEnd} {
			if t, err := time.Parse("15:04", v); err != nil || t.Format("15:04") != v {
				return p.NoticePreferences{}, bad("time")
			}
		}
		if in.QuietStart == in.QuietEnd {
			return p.NoticePreferences{}, bad("time")
		}
	}
	used := map[string]bool{}
	available := c.s.availableChannels()
	for _, r := range in.Rules {
		if used[r.Kind] || r.Kind != "*" && !validKey(r.Kind) || !validNoticeChannels(r.Channels, available) {
			return p.NoticePreferences{}, bad("rules")
		}
		used[r.Kind] = true
	}
	uid := c.login.UserID
	return mutate(c, nil, uid, func(tx *sql.Tx) (p.NoticePreferences, error) {
		v, err := noticeContact(c.ctx(), tx, uid)
		if err != nil {
			return p.NoticePreferences{}, err
		}
		if in.Revision != v.Revision {
			return p.NoticePreferences{}, conflict
		}
		if in.Phone != "" || in.PushToken != "" {
			if c.isBearer || !c.recentCode() {
				return p.NoticePreferences{}, fail(403, "verification_required", "请先使用验证码重新登录，五分钟内绑定通知设备")
			}
			keys, err := c.s.contactKeys()
			if err != nil {
				return p.NoticePreferences{}, err
			}
			if in.Phone != "" {
				var key string
				if err := tx.QueryRowContext(c.ctx(), "SELECT phone_key FROM users WHERE id=?", uid).Scan(&key); err != nil {
					return p.NoticePreferences{}, err
				}
				if !identity.ValidPhone(in.Phone) || c.s.auth.PhoneKey(in.Phone) != key {
					return p.NoticePreferences{}, fail(400, "unverified_phone", "仅可使用当前账号已验证的手机号")
				}
				v.phone, err = keys.Seal(uid+":sms", in.Phone)
				if err != nil {
					return p.NoticePreferences{}, err
				}
			}
			if in.PushToken != "" {
				v.pushKey = c.s.tokenKey(strings.TrimSpace(in.PushToken))
				exists, e := pushConflict(c.ctx(), tx, v.pushKey, uid, "")
				if e != nil {
					return p.NoticePreferences{}, e
				}
				if exists {
					return p.NoticePreferences{}, fail(409, "push_registered", "该设备标识已被使用")
				}
				v.push, err = keys.Seal(uid+":push", strings.TrimSpace(in.PushToken))
				if err != nil {
					return p.NoticePreferences{}, err
				}
			}
		}
		if in.ClearPush {
			v.push, v.pushKey = "", ""
		}
		if in.ClearPhone {
			v.phone = ""
		}
		in.ClearPhone, in.ClearPush, in.Phone, in.PushToken = false, false, "", ""
		in.Revision++
		v.NoticeSettings = in
		if _, err = tx.ExecContext(c.ctx(), "DELETE FROM kit_message_settings WHERE user_id=?", uid); err != nil {
			return p.NoticePreferences{}, err
		}
		if _, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_message_settings(user_id,preferences,phone_box,push_box,push_key) VALUES(?,?,?,?,?)", uid, encoded(in), v.phone, v.push, v.pushKey); err != nil {
			return p.NoticePreferences{}, err
		}
		return c.preferenceResult(tx, v)
	})
}
func (v contactSettings) allows(kind, channel string) bool {
	fallback := channel == "inbox"
	for _, r := range v.Rules {
		if r.Kind == kind {
			return slices.Contains(r.Channels, channel)
		}
		if r.Kind == "*" {
			fallback = slices.Contains(r.Channels, channel)
		}
	}
	return fallback
}

// 按本地时钟逐分钟查找下一个非静默时刻，兼容跨午夜和夏令时跳变。
func (v contactSettings) due(now int64, priority int) int64 {
	if priority == 2 || v.QuietStart == "" {
		return now
	}
	loc, err := time.LoadLocation(v.Timezone)
	if err != nil {
		return now + 3600
	}
	start, end := v.QuietStart, v.QuietEnd
	current := time.Unix(now, 0).In(loc)
	for i := 0; i < 26*60; i++ {
		clock := current.Format("15:04")
		if start < end && (clock < start || clock >= end) || start > end && clock >= end && clock < start {
			return current.Unix()
		}
		current = current.Truncate(time.Minute).Add(time.Minute)
	}
	return current.Unix()
}
