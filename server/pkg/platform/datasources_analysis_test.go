package platform

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/sdk"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func TestSequenceCatalog(t *testing.T) {
	opts := systemTestOptions(t, "YISURKIT_SEQUENCE_TEST")
	f := start(t, func(cfg *Config) {
		cfg.Modules = []string{"datasources"}
		if opts.Driver != "" {
			cfg.Database = ""
			cfg.DatabaseOptions = opts
			cfg.RequireEmptyDatabase = true
		}
	})
	a := f.admin
	now := f.clock.Load()
	prefix := "AC-" + time.Unix(now, 0).UTC().Format("20060102")
	rule := must(a.SaveSequenceRule(ctx, "orders", p.SequenceRule{Key: "orders", Name: "订单号", Prefix: "AC-", Width: 4, WithDate: true, Enabled: true}))
	if rule.Revision != 1 || rule.Issued {
		t.Fatal(rule)
	}
	q := p.Revision{Revision: 1}
	key := sdk.NewKey()
	for range 2 {
		if n := must(a.IssueNumber(ctx, rule.Key, q, key)); n.Number != prefix+"0001" {
			t.Fatal("重复请求应返回已分配的编号", n)
		}
	}
	b, _ := f.login("19900011353")
	_, err := b.IssueNumber(ctx, rule.Key, q, sdk.NewKey())
	wantCode(t, err, "forbidden")
	services := f.app.services()
	rolledBack := errors.New("取消订单")
	err = storage.Within(ctx, services.DB, func(sub context.Context, _ *sql.Tx) error {
		return storage.Write(sub, services.DB, func(tx *sql.Tx) error {
			v, e := services.NextNumber(sub, tx, "orders")
			if e != nil || v != prefix+"0002" {
				t.Fatal("业务事务取号", e, v)
			}
			return rolledBack
		})
	})
	if !errors.Is(err, rolledBack) {
		t.Fatal("未回滚", err)
	}
	type result struct {
		no  string
		err error
	}
	out := make(chan result, 8)
	for range cap(out) {
		go func() { v, e := a.IssueNumber(ctx, rule.Key, q, sdk.NewKey()); out <- result{v.Number, e} }()
	}
	seen := map[string]bool{}
	for range cap(out) {
		v := <-out
		if v.err != nil || seen[v.no] {
			t.Fatal("分配失败或重复", v.err, v.no)
		}
		seen[v.no] = true
	}
	for i := 2; i <= 9; i++ {
		if !seen[fmt.Sprintf("%s%04d", prefix, i)] {
			t.Fatal("流水不连续", i)
		}
	}
	view := must(a.SequenceRules(ctx, p.Page{}))
	if view.Total != 1 || !view.Items[0].Issued {
		t.Fatal(view)
	}
	invalid := rule
	invalid.Prefix = "changed-"
	_, err = a.SaveSequenceRule(ctx, rule.Key, invalid)
	wantCode(t, err, "number_issued")
	rule.Enabled = false
	disabled := must(a.SaveSequenceRule(ctx, rule.Key, rule))
	_, err = a.IssueNumber(ctx, rule.Key, p.Revision{Revision: disabled.Revision}, sdk.NewKey())
	wantCode(t, err, "number_disabled")
	for idx, v := range []struct {
		age        int64
		ms         int
		state, key string
	}{
		{0, 500, "read", "orders"}, {60, 8, "hit", "orders"}, {86400, 730, "error", "orders"}, {90000, 880, "read", "others"}, {11 * 86400, 991, "read", "orders"},
	} {
		if _, err = f.app.db.ExecContext(ctx, `INSERT INTO kit_source_runs(id,node_key,set_key,actor_id,purpose,state,row_count_n,elapsed_ms,created_at,operation,request_id) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, identity.ID(), "primary", v.key, f.session.User.ID, "designer", v.state, idx, v.ms, now-v.age, "DesignerPreview", "example"); err != nil {
			t.Fatal(err)
		}
	}
	trend := must(a.SourceTrends(ctx, p.SourceTrendQuery{Dataset: "orders", Days: 7, Page: p.Page{Limit: 1}}))
	var calls, hits, slow, failed int64
	for _, d := range trend.Points {
		calls += d.Calls
		hits += d.Hits
		slow += d.Slow
		failed += d.Failed
	}
	if calls != 3 || hits != 1 || slow != 2 || failed != 1 || trend.Total != 2 || len(trend.Points) != 7 || len(trend.Slow) != 1 || trend.Slow[0].DurationMs != 730 || !strings.HasPrefix(trend.Slow[0].Operation, "Designer") {
		t.Fatal("按天统计或筛选错误", trend)
	}
	hours := must(a.SourceTrends(ctx, p.SourceTrendQuery{Days: 1, Threshold: 600}))
	if len(hours.Points) != 24 || hours.Total != 0 {
		t.Fatal("按小时统计错误", hours)
	}
	_, err = b.SourceTrends(ctx, p.SourceTrendQuery{})
	wantCode(t, err, "forbidden")
}
