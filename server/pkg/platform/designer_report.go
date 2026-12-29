package platform

import (
	"bytes"
	"database/sql"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/exchange"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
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

// 每张图只保留分组结果。同一来源的多张图表共用一次读取，分别计算筛选后的记录数。
type designAggregate struct {
	chart          p.DesignerChart
	match          func(string) bool
	groups         map[string]p.DesignerPoint
	matched, total int
	index          int
}

func (a *designAggregate) add(r map[string]string) error {
	v, groups := a.chart, a.groups
	if !a.match(r[v.Filter]) {
		return nil
	}
	a.matched++
	if a.matched > designerLimit {
		return designInvalid(v.Title + " 的筛选结果超过 2000 条，请缩小筛选范围")
	}
	label := "全部"
	if v.Group != "" {
		label = r[v.Group]
		if label == "" {
			label = "未填写"
		}
	}
	if len([]rune(label)) > 128 {
		return designInvalid("分组内容超过 128 个字符，请选择简短字段")
	}
	g := groups[label]
	g.Group = label
	value := 1.0
	if v.Aggregate != "count" {
		if r[v.Field] == "" {
			return nil
		}
		n, e := strconv.ParseFloat(r[v.Field], 64)
		if e != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			return designInvalid("数值源包含无效值")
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
		return designInvalid("统计结果超出安全数值范围")
	}
	g.Count++
	a.total++
	groups[label] = g
	if len(groups) > 200 {
		return designInvalid("分组超过 200 个，请调整分组字段或筛选条件")
	}
	return nil
}

func (a *designAggregate) result() (out p.DesignerSeries, err error) {
	v := a.chart
	out = p.DesignerSeries{Key: v.Key, Points: []p.DesignerPoint{}, Total: a.total}
	for _, g := range a.groups {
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
	out := p.DesignerReport{Version: doc.Version, At: c.now(), Charts: make([]p.DesignerSeries, len(doc.Charts))}
	if doc.Kind != "report" {
		return out, bad("kind")
	}
	type plan struct {
		data   designerDataset
		charts []*designAggregate
	}
	bySource := map[string]*plan{}
	var sources []*plan
	for i, v := range doc.Charts {
		if v.Kind == "note" {
			out.Charts[i] = p.DesignerSeries{Key: v.Key, Points: []p.DesignerPoint{}}
			continue
		}
		source := bySource[v.Source]
		if source == nil {
			data, err := c.describeDesignSource(v.Source, export)
			if err != nil {
				return out, err
			}
			source = &plan{data: data}
			bySource[v.Source] = source
			sources = append(sources, source)
		}
		match, err := checkChart(v, source.data)
		if err != nil {
			return out, err
		}
		source.charts = append(source.charts, &designAggregate{chart: v, match: match, index: i, groups: map[string]p.DesignerPoint{}})
	}
	for _, source := range sources {
		err := source.data.scan(func(row map[string]string) error {
			for _, chart := range source.charts {
				if e := chart.add(row); e != nil {
					return e
				}
			}
			return nil
		})
		if err != nil {
			return out, err
		}
		for _, chart := range source.charts {
			if out.Charts[chart.index], err = chart.result(); err != nil {
				return out, err
			}
		}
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
