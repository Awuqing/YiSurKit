// Package queue 定义按主题发布、领取与确认消息的通用接口。可以独立于管理后台使用。
package queue

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

const MaxPayload = 256 << 10

var (
	ErrInvalid    = errors.New("队列参数无效")
	ErrConflict   = errors.New("同一消息键已用于不同内容")
	ErrLeaseLost  = errors.New("消息租约无效或已过期")
	ErrNotPending = errors.New("消息状态不允许此操作")
)

// Message.Key 在一个主题内唯一。Failures 仅统计已确认的失败次数。
type Message struct {
	Key      string
	Payload  []byte
	Failures int
}

// ValidKey 检查主题或消息键，长度按 UTF-8 字节计算。
func ValidKey(s string) bool {
	return len(s) > 0 && len(s) <= 191 && utf8.ValidString(s) && strings.TrimSpace(s) == s && !strings.ContainsRune(s, 0)
}

type Outcome uint8

const (
	Ack     Outcome = iota + 1 // 外部操作已完成
	Retry                      // 计入失败次数，按策略重试或隔离
	Release                    // 主动交还，不消耗重试次数
)

// Receipt 只对应一次领取。处理最晚在 HandleBy 前结束，并给确认留出时间。
// Resolve 须在存储端原子核对持有者与截止时间，旧持有者不能确认新一轮投递。
type Receipt struct {
	Message
	HandleBy time.Time
	Resolve  func(context.Context, Outcome) error
}

type Publisher interface {
	Publish(context.Context, string, []byte) error
}
type Receiver interface {
	// 暂时无消息时立即返回 nil,nil。
	Receive(context.Context) (*Receipt, error)
}
type Broker interface {
	Publisher
	Receiver
	RetryDead(context.Context, string) error
}

// Forward 返回可直接交给 Run 的转发方法。目标确认发布成功后才确认源消息。
func Forward(dst Publisher) func(context.Context, Message) error {
	if dst == nil {
		return nil
	}
	return func(ctx context.Context, msg Message) error { return dst.Publish(ctx, msg.Key, msg.Payload) }
}
