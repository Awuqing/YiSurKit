// Package content 管理文章的编辑版、公开版和展示期限。宿主负责存储、权限检查和事务。
package content

import (
	"errors"
	"strings"
	"unicode/utf8"
)

var (
	ErrAction = errors.New("文章操作无效")
	ErrWindow = errors.New("发布时间范围无效")
	ErrDenied = errors.New("没有发布权限")
	ErrState  = errors.New("文章状态已变化")
)

type Schedule struct {
	Starts, Ends int64
	Pinned       bool
}

type Publication struct {
	Revision, Published int64
	State               string
	Schedule
}

// Next 返回新修订。保存或恢复草稿不会覆盖公开版本，也不会改变原展示期限。
func (p Publication) Next(action string, schedule Schedule, now int64, canPublish bool) (Publication, error) {
	next := p
	next.Revision++
	next.State = "draft"
	switch action {
	case "draft", "restore":
	case "submit":
		next.State = "pending"
	case "publish":
		if !canPublish {
			return p, ErrDenied
		}
		if schedule.Starts == 0 {
			schedule.Starts = now
		}
		if schedule.Starts < 0 || schedule.Ends != 0 && schedule.Ends <= max(now, schedule.Starts) {
			return p, ErrWindow
		}
		next.Schedule = schedule
		next.State = "published"
		next.Published = next.Revision
	case "withdraw", "archive":
		if !canPublish || action == "withdraw" && p.Published == 0 {
			return p, ErrDenied
		}
		next.Published = 0
		next.Schedule = Schedule{}
		next.State = "archived"
	case "return":
		if !canPublish || p.State != "pending" {
			return p, ErrState
		}
	default:
		return p, ErrAction
	}
	return next, nil
}

// DisplayState 仅用于显示，不写回数据库。
func (p Publication) DisplayState(now int64) string {
	if p.State == "published" {
		if p.Starts > now {
			return "scheduled"
		}
		if p.Ends != 0 && p.Ends <= now {
			return "expired"
		}
	}
	return p.State
}
func ValidBody(text string, limit int) bool {
	return strings.TrimSpace(text) != "" && utf8.ValidString(text) && len(text) <= limit && !strings.ContainsRune(text, 0)
}
func ValidLine(value string, limit int) bool {
	return strings.TrimSpace(value) != "" && utf8.ValidString(value) && utf8.RuneCountInString(value) <= limit && !strings.ContainsAny(value, "\x00\r\n")
}
func ValidArticle(title, category, body, summary string) bool {
	return ValidLine(title, 160) && ValidLine(category, 64) && ValidBody(body, 60000) && (summary == "" || ValidLine(summary, 400))
}
