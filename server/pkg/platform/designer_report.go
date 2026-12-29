package platform

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"math"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/exchange"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func designDay(t int64) string { return time.Unix(t, 0).UTC().Format(time.DateOnly) }

// 条件只在已授权的列和值上执行，不拼接用户输入到查询语句。
func designFilter(v p.DesignerChart, d designerDataset) (func(string) bool, error) {
	invalid := designInvalid("请检查筛选条件和数值范围")
	if v.Filter == "" {
		if v.Compare != "" || v.Second != "" {
			return nil, invalid
		}
		return func(string) bool { return true }, nil
	}
	if !d.has(v.Filter) || v.Second != "" && v.Compare != "between" {
		return nil, invalid
	}
	switch v.Compare {
	case "", "eq":
		return func(s string) bool { return s == v.Equals }, nil
	case "neq":
		return func(s string) bool { return s != v.Equals }, nil
	case "contains":
		if v.Equals == "" {
			return nil, invalid
		}
		return func(s string) bool { return strings.Contains(s, v.Equals) }, nil
	case "empty", "not_empty":
		return func(s string) bool { return (s == "") == (v.Compare == "empty") }, nil
	case "gt", "gte", "lt", "lte", "between":
		if !slices.ContainsFunc(d.columns, func(o p.DesignerOption) bool { return o.Value == v.Filter && o.Numeric }) {
			return nil, invalid
		}
		a, ok := designDecimal(v.Equals)
		b, bok := designDecimal(v.Second)
		if !ok || v.Compare == "between" && (!bok || a > b) {
			return nil, invalid
		}
		return func(s string) bool {
			n, e := strconv.ParseFloat(s, 64)
			if e != nil || math.IsNaN(n) || math.IsInf(n, 0) {
				return false
			}
			switch v.Compare {
			case "gt":
				return n > a
			case "gte":
				return n >= a
			case "lt":
				return n < a
			case "lte":
				return n <= a
			default:
				return n >= a && n <= b
			}
		}, nil
	default:
		return nil, invalid
	}
}
func checkChart(v p.DesignerChart, d designerDataset) (func(string) bool, error) {
	if !slices.Contains([]string{"count", "sum", "avg", "min", "max"}, v.Aggregate) || v.Group != "" && !d.has(v.Group) || v.Filter != "" && !d.has(v.Filter) || v.Kind == "metric" && v.Group != "" || v.Kind != "metric" && v.Group == "" {
		return nil, designInvalid("请检查图表的分组、筛选和统计规则")
	}
	if v.Aggregate != "count" && !slices.ContainsFunc(d.columns, func(o p.DesignerOption) bool { return o.Value == v.Field && o.Numeric }) {
		return nil, designInvalid("请选择可见的数值字段")
	}
	return designFilter(v, d)
}
func designSeries(v p.DesignerChart, d designerDataset) (out p.DesignerSeries, err error) {
	match, err := checkChart(v, d)
	if err != nil {
		return out, err
	}
	out.Key = v.Key
	out.Points = []p.DesignerPoint{}
	groups := map[string]p.DesignerPoint{}
	for _, r := range d.rows {
		if !match(r[v.Filter]) {
			continue
		}
		label := "全部"
		if v.Group != "" {
			label = r[v.Group]
			if label == "" {
				label = "未填写"
			}
		}
		if len([]rune(label)) > 128 {
			return out, designInvalid("分组内容超过 128 个字符，请选择简短字段")
		}
		g := groups[label]
		g.Group = label
		value := 1.0
		if v.Aggregate != "count" {
			if r[v.Field] == "" {
				continue
			}
			n, e := strconv.ParseFloat(r[v.Field], 64)
			if e != nil || math.IsNaN(n) || math.IsInf(n, 0) {
				return out, designInvalid("数值源包含无效值")
			}
			value = n
		}
		switch v.Aggregate {
		case "min":
			if g.Count == 0 || value < g.Value {
				g.Value = value
			}
		case "max":
			if g.Count == 0 || value > g.Value {
				g.Value = value
			}
		default:
			g.Value += value
		}
		if math.Abs(g.Value) > 1<<53-1 {
			return out, designInvalid("统计结果超出安全数值范围")
		}
		g.Count++
		out.Total++
		groups[label] = g
		if len(groups) > 200 {
			return out, designInvalid("分组超过 200 个，请调整分组字段或筛选条件")
		}
	}
	for _, g := range groups {
		if v.Aggregate == "avg" {
			g.Value /= float64(g.Count)
		}
		if v.Kind == "pie" && g.Value < 0 {
			return out, designInvalid("饼图不能包含负值")
		}
		out.Points = append(out.Points, g)
	}
	sort.Slice(out.Points, func(i, j int) bool { return out.Points[i].Group < out.Points[j].Group })
	return
}
func (c *request) designReport(doc p.DesignerDocument, export bool) (p.DesignerReport, error) {
	out := p.DesignerReport{Version: doc.Version, At: c.now(), Charts: []p.DesignerSeries{}}
	if doc.Kind != "report" {
		return out, bad("kind")
	}
	sources := map[string]designerDataset{}
	for _, v := range doc.Charts {
		if v.Kind == "note" {
			out.Charts = append(out.Charts, p.DesignerSeries{Key: v.Key, Points: []p.DesignerPoint{}})
			continue
		}
		data, ok := sources[v.Source]
		if !ok {
			var e error
			data, e = c.designDataset(v.Source, true, export)
			if e != nil {
				return out, e
			}
			sources[v.Source] = data
		}
		chart, e := designSeries(v, data)
		if e != nil {
			return out, e
		}
		out.Charts = append(out.Charts, chart)
	}
	return out, nil
}
func designerReport(c *request, in p.DesignerQuery) (out p.DesignerReport, e error) {
	d, e := readDesign(c.ctx(), c.s.db, c.path("key"))
	if e != nil {
		return out, e
	}
	doc := d.live
	if in.Draft {
		if !c.editsDesign(d) {
			return out, denied
		}
		doc = d.draft
	} else if !c.canViewDesign(d) {
		return out, denied
	}
	return c.designReport(doc, false)
}
func designerExport(c *request, _ p.Empty) (out p.DesignerDownload, err error) {
	key := c.path("key")
	d, e := readDesign(c.ctx(), c.s.db, key)
	if e != nil {
		return out, e
	}
	if !c.canExportDesign(d) {
		return out, denied
	}
	var headers []string
	var lines [][]string
	if d.live.Kind == "form" {
		fields := c.designFields(d, d.live)
		headers = []string{"记录编号", "提交人", "时间 UTC", "版本"}
		for _, f := range fields {
			headers = append(headers, f.Key)
		}
		data, e := c.readDesignEntries(c.ctx(), d, designerLimit, 0)
		if e != nil {
			return out, e
		}
		if data.Total > designerLimit {
			return out, largeDataset
		}
		for _, row := range data.Items {
			values := map[string]string{}
			for _, v := range row.Values {
				values[v.Key] = v.Value
			}
			line := []string{row.ID, row.Author, time.Unix(row.CreatedAt, 0).UTC().Format(time.RFC3339), strconv.FormatInt(row.Version, 10)}
			for _, f := range fields {
				line = append(line, values[f.Key])
			}
			lines = append(lines, line)
		}
	} else {
		result, e := c.designReport(d.live, true)
		if e != nil {
			return out, e
		}
		headers = []string{"图表", "分组", "结果", "样本数"}
		for i, series := range result.Charts {
			if v := d.live.Charts[i]; v.Kind == "note" {
				lines = append(lines, []string{v.Title, v.Body, "", ""})
				continue
			}
			for _, g := range series.Points {
				lines = append(lines, []string{d.live.Charts[i].Title, g.Group, strconv.FormatFloat(g.Value, 'f', -1, 64), strconv.Itoa(g.Count)})
			}
		}
	}
	var buf bytes.Buffer
	if e = exchange.Write(&buf, "xlsx", headers, func(emit func([]string) error) error {
		for _, line := range lines {
			if err := emit(line); err != nil {
				return err
			}
		}
		return nil
	}); e != nil {
		return out, exchangeFailure(e)
	}
	if buf.Len() > 8<<20 {
		return out, exchangeFailure(exchange.ErrLimit)
	}
	return mutate(c, nil, key, func(tx *sql.Tx) (p.DesignerDownload, error) {
		cur, e := readDesign(c.ctx(), tx, key)
		if e != nil {
			return out, e
		}
		if !c.canExportDesign(cur) || cur.live.Version != d.live.Version {
			return out, conflict
		}
		return p.DesignerDownload{Data: buf.Bytes(), Rows: len(lines)}, nil
	})
}
func designerSubscribe(c *request, in p.DesignerSubscription) (p.Empty, error) {
	key := c.path("key")
	if !slices.Contains([]int{0, 60, 1440, 10080}, in.Minutes) {
		return p.Empty{}, bad("minutes")
	}
	return mutate(c, nil, key, func(tx *sql.Tx) (p.Empty, error) {
		uid := c.session.User.ID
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
		_, e = tx.ExecContext(c.ctx(), "INSERT INTO kit_designer_subscriptions(doc_key,user_id,minutes_n,next_at) VALUES(?,?,?,?)", key, uid, in.Minutes, c.now()+int64(in.Minutes)*60)
		return p.Empty{}, e
	})
}

type designerDue struct {
	key, uid string
	minutes  int
	next     int64
}

func runDesigner(ctx context.Context, s *Server) {
	if !s.cfg.active["messages"] {
		return
	}
	rows, e := storage.List(ctx, s.db, `SELECT doc_key,user_id,minutes_n,next_at FROM kit_designer_subscriptions WHERE next_at<=? ORDER BY next_at LIMIT 8`, []any{s.now()}, func(r scanner) (v designerDue, e error) { e = r.Scan(&v.key, &v.uid, &v.minutes, &v.next); return })
	if e != nil {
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
	return &request{s: s, actor: actor, session: p.Session{User: actor.User, Role: actor.Role, Owner: owner}, r: (&http.Request{}).WithContext(ctx)}, nil
}
func (s *Server) sendDesigner(ctx context.Context, v designerDue) {
	c, e := s.scheduledReader(ctx, s.db, v.uid)
	d, readErr := readDesign(ctx, s.db, v.key)
	if e != nil || readErr != nil || !c.canSubscribeDesign(d) {
		if e == nil && readErr == nil || e == identity.ErrExpired || e == sql.ErrNoRows {
			_, _ = s.db.ExecContext(ctx, "DELETE FROM kit_designer_subscriptions WHERE doc_key=? AND user_id=? AND next_at=?", v.key, v.uid, v.next)
		}
		return
	}
	report, e := c.designReport(d.live, false)
	if e != nil {
		_, _ = s.db.ExecContext(ctx, "UPDATE kit_designer_subscriptions SET next_at=? WHERE doc_key=? AND user_id=? AND next_at=?", s.now()+900, v.key, v.uid, v.next)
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
	_ = storage.Write(ctx, s.db, func(tx *sql.Tx) error {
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
		if e = revisionUpdated(tx.ExecContext(ctx, "UPDATE kit_designer_subscriptions SET next_at=? WHERE doc_key=? AND user_id=? AND next_at=? AND minutes_n=?", s.now()+int64(v.minutes)*60, v.key, v.uid, v.next, v.minutes)); e != nil {
			return e
		}
		if e = s.inbox(ctx, tx, v.uid, "designer", d.live.Title, strings.Join(parts, "\n"), "/designer?id="+v.key); e != nil {
			return e
		}
		return identity.Audit(ctx, tx, v.uid, "DesignerDelivery", v.key, identity.ID(), s.now())
	})
}
