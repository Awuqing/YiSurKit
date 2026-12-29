package queue

import (
	"context"
	"errors"
	"testing"
	"time"
)

type receiver func(context.Context) (*Receipt, error)

func (f receiver) Receive(ctx context.Context) (*Receipt, error) { return f(ctx) }

func TestConsume(t *testing.T) {
	for _, scenario := range []struct {
		name    string
		expired bool
		handler func(context.CancelFunc) error
		want    Outcome
	}{
		{"done", false, func(stop context.CancelFunc) error { stop(); return nil }, Ack},
		{"panic", false, func(context.CancelFunc) error { panic("business") }, Retry},
		{"error", false, func(context.CancelFunc) error { return errors.New("temporary") }, Retry},
		{"cancel", false, func(stop context.CancelFunc) error { stop(); return context.Canceled }, Release},
		{"late", true, nil, Release},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			settled := 0
			invoked := false
			input := receiver(func(context.Context) (*Receipt, error) {
				until := time.Now().Add(time.Second)
				if scenario.expired {
					until = time.Now().Add(-time.Second)
				}
				return &Receipt{Message: Message{Key: "k"}, HandleBy: until, Resolve: func(call context.Context, result Outcome) error {
					cancel()
					settled++
					if call.Err() != nil || result != scenario.want {
						t.Fatalf("确认结果 %d, %v", result, call.Err())
					}
					return nil
				}}, nil
			})
			err := Run(ctx, input, time.Millisecond, func(call context.Context, msg Message) error {
				invoked = true
				if _, ok := call.Deadline(); !ok {
					t.Fatal("缺少截止时间")
				}
				return scenario.handler(cancel)
			})
			if err != context.Canceled || settled != 1 || invoked == scenario.expired {
				t.Fatal("领取或确认次数异常", err)
			}
		})
	}
}
func TestInvalidAdapter(t *testing.T) {
	input := receiver(func(context.Context) (*Receipt, error) { return &Receipt{}, nil })
	if err := Run(context.Background(), input, time.Millisecond, func(context.Context, Message) error { return nil }); err != ErrInvalid {
		t.Fatal("无效凭证不应交付")
	}
	if Forward(nil) != nil {
		t.Fatal("缺少投递目标")
	}
}
