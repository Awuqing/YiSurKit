// Package jobs 提供注册方法白名单、持久化调度和多进程共享的异步队列。
// 业务处理在领取事务之外执行。带租约的运行记录防止过期执行器覆盖新结果。
package jobs

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Awuqing/YiSurKit/server/pkg/httpkit"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const (
	Queued       = "queued"
	Running      = "running"
	Pausing      = "pausing"
	Paused       = "paused"
	Cancelling   = "cancelling"
	Cancelled    = "cancelled"
	Succeeded    = "succeeded"
	Failed       = "failed"
	TimedOut     = "timed_out"
	leaseSeconds = 30
)

var (
	ErrInvalid  = errors.New("请核对任务方法、参数和执行策略")
	ErrConflict = errors.New("任务状态、版本或幂等键冲突")
	ErrLease    = errors.New("本次任务的执行租约已结束")
	validKey    = regexp.MustCompile("^[a-z][a-z0-9_-]{0,62}$").MatchString
	validID     = regexp.MustCompile("^[A-Za-z0-9_.:-]{1,128}$").MatchString
)

type Method struct {
	Definition p.JobMethod
	Run        func(context.Context, *Execution) (Result, error)
}

// Failure 仅用于开发者明确允许展示的错误。其他错误和 panic 不会直接进入执行日志。
type Failure struct{ Code, Detail string }

func (e *Failure) Error() string { return e.Code }

type Result struct{ Summary, FileID string }

type Observe func(ctx context.Context, parent, operation string) (context.Context, func(bool))

type Options struct {
	Observe Observe
	DB      *sql.DB
	Clock   func() time.Time
	Methods []Method
	Maximum int
	Wake    func()
	Node    string
}

type Engine struct {
	observe    Observe
	db         *sql.DB
	now        func() time.Time
	methods    map[string]Method
	node, lock string
	maximum    int
	wake       func()
	mu         sync.Mutex
	stopping   bool
	workers    sync.WaitGroup
	active     map[string]context.CancelFunc
	lastBeat   int64
	tickMu     sync.Mutex
}

func uid() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic("生成任务编号失败")
	}
	return hex.EncodeToString(b)
}

func digest(text string) string {
	h := sha256.Sum256([]byte(text))
	return hex.EncodeToString(h[:])
}

func encode(v any) string {
	b, e := json.Marshal(v)
	if e != nil {
		panic("任务数据无法序列化")
	}
	return string(b)
}

func validText(s string, limit int) bool {
	return len(s) <= limit && utf8.ValidString(s) && !strings.ContainsRune(s, '\x00')
}

func validMethod(m Method) bool {
	d := m.Definition
	if m.Run == nil || !validKey(d.Key) || d.Name == "" || !validText(d.Name, 128) || !validText(d.Description, 1024) {
		return false
	}
	seen := map[string]bool{}
	for _, a := range d.Parameters {
		if !validKey(a.Name) || seen[a.Name] || !slices.Contains([]string{"integer", "string", "boolean"}, a.Kind) || !validText(a.Description, 512) {
			return false
		}
		seen[a.Name] = true
	}
	return true
}

// Open 需要 storage.OpenApplication 的连接池。未指定并发上限时取 64，初始并发为 2。
func Open(ctx context.Context, opts Options) (*Engine, error) {
	if opts.Clock == nil {
		opts.Clock = time.Now
	}
	if opts.Wake == nil {
		opts.Wake = func() {}
	}
	if opts.Node == "" {
		opts.Node = uid()
	}
	if opts.Maximum == 0 {
		opts.Maximum = 64
	}
	if opts.DB == nil || opts.Maximum < 1 || opts.Maximum > 64 || !validID(opts.Node) {
		return nil, ErrInvalid
	}
	e := &Engine{observe: opts.Observe, db: opts.DB, now: opts.Clock, methods: map[string]Method{}, node: opts.Node, maximum: opts.Maximum, wake: opts.Wake, active: map[string]context.CancelFunc{}}
	for _, m := range opts.Methods {
		if !validMethod(m) || e.methods[m.Definition.Key].Run != nil {
			return nil, fmt.Errorf("任务方法名称、描述或参数定义无效")
		}
		m.Definition.Parameters = append([]p.JobParameter{}, m.Definition.Parameters...)
		e.methods[m.Definition.Key] = m
	}
	if storage.DialectFor(e.db) != storage.SQLite {
		e.lock = " FOR UPDATE"
	}
	if err := migrate(ctx, e.db); err != nil {
		return nil, err
	}
	return e, nil
}

// Validate 校验计划或工作流中引用的注册方法及其参数，不修改传入的任务配置。
func (e *Engine) Validate(spec p.JobSpec) error { return e.validate(&spec) }

func (e *Engine) validate(s *p.JobSpec) error {
	m, ok := e.methods[s.Method]
	if !ok || len(s.Arguments) > 4096 {
		return ErrInvalid
	}
	if strings.TrimSpace(s.Arguments) == "" {
		s.Arguments = "{}"
	}
	var values map[string]json.RawMessage
	if httpkit.StrictJSON([]byte(s.Arguments), &values) != nil || values == nil {
		return ErrInvalid
	}
	supplied := 0
	for _, field := range m.Definition.Parameters {
		val, found := values[field.Name]
		if !found {
			if field.Required {
				return ErrInvalid
			}
			continue
		}
		supplied++
		if string(val) == "null" {
			return ErrInvalid
		}
		switch field.Kind {
		case "integer":
			var n int64
			if json.Unmarshal(val, &n) != nil {
				return ErrInvalid
			}
		case "boolean":
			var b bool
			if json.Unmarshal(val, &b) != nil {
				return ErrInvalid
			}
		case "string":
			var str string
			if json.Unmarshal(val, &str) != nil || !validText(str, 2048) {
				return ErrInvalid
			}
		}
	}
	if supplied != len(values) {
		return ErrInvalid
	}
	s.Arguments = encode(values)
	if len(s.Arguments) > 4096 {
		return ErrInvalid
	}
	if s.Queue == "" {
		s.Queue = "default"
	}
	if s.TimeoutSeconds == 0 {
		s.TimeoutSeconds = 300
	}
	if s.WaitSeconds == 0 {
		s.WaitSeconds = 86400
	}
	if s.Backoff == "" {
		s.Backoff = "constant"
	}
	if s.RetrySeconds == 0 {
		s.RetrySeconds = 30
	}
	if s.RetentionSeconds == 0 {
		s.RetentionSeconds = 86400
	}
	for _, policy := range []string{s.TimeoutPolicy, s.WaitPolicy} {
		if policy != "" && policy != "fail" && policy != "retry" {
			return ErrInvalid
		}
	}
	if s.Node != "" && !validID(s.Node) || !validKey(s.Queue) || s.Priority < 0 || s.Priority > 100 || s.TimeoutSeconds < 1 || s.TimeoutSeconds > 86400 || s.WaitSeconds < 1 || s.WaitSeconds > 30*86400 || s.Retries < 0 || s.Retries > 20 || s.RetrySeconds < 1 || s.RetrySeconds > 86400 || s.Backoff != "constant" && s.Backoff != "exponential" || s.RetentionSeconds < 60 || s.RetentionSeconds > 365*86400 {
		return ErrInvalid
	}
	return nil
}

func (e *Engine) Wake() { e.wake() }

func (e *Engine) write(ctx context.Context, fn func(*sql.Tx) error) error {
	return storage.Write(ctx, e.db, fn)
}

// Enqueue 可由业务直接使用。使用 EnqueueTx 可让业务写入与分发共同提交。
// event 非空时记为事件触发，同一事件使用相同的幂等键进行重投。
func (e *Engine) Enqueue(ctx context.Context, in p.JobSubmit, event string) (out p.JobItem, err error) {
	err = e.write(ctx, func(tx *sql.Tx) error {
		var x error
		out, x = e.EnqueueTx(ctx, tx, in, event)
		return x
	})
	if err == nil {
		e.Wake()
	}
	return
}

func (e *Engine) EnqueueTx(ctx context.Context, tx *sql.Tx, in p.JobSubmit, event string) (p.JobItem, error) {
	source := "business"
	if event != "" {
		if !validID(event) {
			return p.JobItem{}, ErrInvalid
		}
		source = "event"
	}
	return e.submit(ctx, tx, in, source, event, "")
}

// EventTx 按订阅与事件 ID 固定幂等键，把任务和本次消费结果写入同一事务。
func (e *Engine) EventTx(ctx context.Context, tx *sql.Tx, spec p.JobSpec, event, eventID, deliveryID, resource string, version int) (p.JobItem, error) {
	if version < 1 || len(resource) > 191 || !validID(event) || !validID(eventID) || !validID(deliveryID) || e.validate(&spec) != nil {
		return p.JobItem{}, ErrInvalid
	}
	if _, err := e.guard(ctx, tx); err != nil {
		return p.JobItem{}, err
	}
	input := submission{JobSubmit: p.JobSubmit{Spec: spec, IdempotencyKey: deliveryID}, Source: "event", Event: event, EventID: eventID, EventVersion: version, EventResource: resource}
	return e.insert(ctx, tx, input, e.now().Unix())
}

func (e *Engine) Submit(ctx context.Context, tx *sql.Tx, in p.JobSubmit, actor string) (p.JobItem, error) {
	if actor == "" {
		return p.JobItem{}, ErrInvalid
	}
	return e.submit(ctx, tx, in, "manual", "", actor)
}
func (e *Engine) submit(ctx context.Context, tx *sql.Tx, in p.JobSubmit, source, event, actor string) (p.JobItem, error) {
	if !validID(in.IdempotencyKey) || e.validate(&in.Spec) != nil {
		return p.JobItem{}, ErrInvalid
	}
	if _, err := e.guard(ctx, tx); err != nil {
		return p.JobItem{}, err
	}
	return e.insert(ctx, tx, submission{JobSubmit: in, Source: source, Event: event, Actor: actor}, e.now().Unix())
}
