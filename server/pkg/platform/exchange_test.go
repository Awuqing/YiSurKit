package platform

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/exchange"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func TestExchangeLifecycle(t *testing.T) {
	cfg := newConfig(t)
	cfg.Modules = []string{"exchange"}
	cfg.Limits.Users = 3
	opts := systemTestOptions(t, "YISURKIT_EXCHANGE_TEST")
	if opts.Driver != "" {
		cfg.Database = ""
		cfg.DatabaseOptions = opts
		cfg.RequireEmptyDatabase = true
	}
	now := time.Now().Unix()
	cfg.Clock = func() time.Time { return time.Unix(now, 0) }
	app := must(Open(ctx, cfg))
	defer app.Close()
	b := oxsLogin(t, app, owner)
	other := oxsLogin(t, app, "19900000009")
	other.call("GET", "/v1/exchange", nil, nil, 403)
	var catalog p.ExchangeCatalog
	b.call("GET", "/v1/exchange", nil, &catalog, 200)
	if len(catalog.Users) < 5 || len(catalog.Units) < 4 {
		t.Fatal("缺少字段清单")
	}
	for _, format := range []string{"xlsx", "csv", "json"} {
		var sample p.ExchangePart
		b.call("POST", "/v1/exchange/sample", p.ExchangeSample{Resource: "users", Format: format}, &sample, 200)
		result, e := exchange.Read(format, sample.Data, nil)
		if e != nil || result.Rows != 0 || len(result.Headers) < 4 {
			t.Fatal("样表损坏", format, e)
		}
	}
	fetch := func(id string) p.ExchangeJob {
		t.Helper()
		return must(scanExchange(app.db.QueryRowContext(ctx, exchangeSelect+"id=?", id)))
	}
	base := func(id string) string { return "/v1/exchange/jobs/" + id }
	start := func(resource, format string, data []byte, columns []p.ExchangeColumn, duplicate string, check bool) p.ExchangeJob {
		t.Helper()
		var job p.ExchangeJob
		b.call("POST", "/v1/exchange/jobs", p.ExchangeRequest{Kind: "import", Plan: p.ExchangePlan{Resource: resource, Format: format}, Size: int64(len(data)), Digest: fmt.Sprintf("%x", sha256.Sum256(data))}, &job, 200)
		for i := 0; i*exchange.Chunk < len(data); i++ {
			body := p.ExchangePart{Index: i, Data: data[i*exchange.Chunk : min(len(data), (i+1)*exchange.Chunk)]}
			b.call("PUT", base(job.ID)+"/part", body, nil, 200)
			b.call("PUT", base(job.ID)+"/part", body, nil, 200)
		}
		var headers p.ExchangeHeaders
		b.call("POST", base(job.ID)+"/columns", nil, &headers, 200)
		if headers.Rows == 0 {
			t.Fatal("未解析数据")
		}
		b.call("POST", base(job.ID)+"/submit", p.ExchangeSubmit{Columns: columns, Duplicate: duplicate, CheckOnly: check}, &job, 200)
		runExchange(ctx, app)
		job = fetch(job.ID)
		if job.State == "failed" {
			t.Fatal(job.Failure)
		}
		return job
	}
	units := []p.ExchangeColumn{{Key: "key", Header: "code"}, {Key: "name", Header: "team"}, {Key: "parent", Header: "supervisor"}}
	source := []byte("code,team,supervisor\nops,营运,root\nbranch,分部,ops\nroot,越权,ops\nmissing,失联,unknown")
	dry := start("units", "csv", source, units, "error", true)
	if dry.Done != 4 || dry.Errors != 2 || !dry.CheckOnly || dry.State != "partial" {
		t.Fatalf("预校验异常 %+v", dry)
	}
	var count int
	if err := app.db.QueryRowContext(ctx, "SELECT count(*) FROM kit_units").Scan(&count); err != nil || count != 1 {
		t.Fatal("预校验写入业务数据")
	}
	real := start("units", "csv", source, units, "error", false)
	if real.Errors != 2 || real.Done != 4 || real.ResultSize == 0 {
		t.Fatalf("导入错误报告 %+v", real)
	}
	var file p.ExchangePart
	b.call("GET", base(real.ID)+"/part", nil, &file, 200)
	var issues p.ExchangeIssues
	b.call("GET", base(real.ID)+"/issues?offset=1&limit=1", nil, &issues, 200)
	if len(issues.Items) != 1 || issues.Total != 2 || issues.Items[0].Line != 5 || !slices.Equal(issues.Items[0].Values, []string{"missing", "失联", "unknown"}) || len(issues.Columns) != 3 || issues.Columns[2].Key != "parent" {
		t.Fatal("错误行映射或分页异常", issues)
	}
	other.call("GET", base(real.ID)+"/issues", nil, nil, 403)
	if !bytes.Contains(file.Data, []byte("根部门")) || !bytes.Contains(file.Data, []byte("上级部门")) {
		t.Fatal("缺少定位信息")
	}
	skip := start("units", "csv", source, units, "skip", false)
	if skip.Skipped != 2 || skip.Errors != 2 {
		t.Fatal("重复数据策略异常")
	}
	users := []p.ExchangeColumn{{Key: "phone", Header: "phone"}, {Key: "name", Header: "name"}, {Key: "unit", Header: "dept"}, {Key: "email", Header: "mail"}, {Key: "revision", Header: "rev"}}
	accounts := []byte(`[{"phone":"19900000004","name":"初始名字","dept":"ops","mail":"initial@example.test","rev":""},{"phone":"19900000005","name":"超配额"},{"phone":"` + owner + `","name":"保护账号"}]`)
	imported := start("users", "json", accounts, users, "error", false)
	if imported.Errors != 2 || imported.Done != 3 {
		t.Fatalf("配额或初始管理员保护无效 %+v", imported)
	}
	b.call("GET", base(imported.ID)+"/issues", nil, &issues, 200)
	if len(issues.Items) != 2 || len(issues.Columns) != len(users) || issues.Items[0].Values[1] != "超配额" {
		t.Fatal("JSON 错误行无法定位")
	}
	var input bytes.Buffer
	err := exchange.Write(&input, "xlsx", []string{"phone", "name", "dept", "mail", "rev"}, func(emit func([]string) error) error {
		return emit([]string{"19900000004", "已修改", "branch", "updated@example.test", "1"})
	})
	if err != nil {
		t.Fatal(err)
	}
	changed := start("users", "xlsx", input.Bytes(), users, "update", false)
	if changed.Errors != 0 || changed.State != "completed" {
		t.Fatalf("普通用户更新失败 %+v", changed)
	}
	changedAgain := start("users", "xlsx", input.Bytes(), users, "update", false)
	if changedAgain.Errors != 1 {
		t.Fatal("未保护旧版本")
	}
	b.call("GET", base(changedAgain.ID)+"/issues", nil, &issues, 200)
	if len(issues.Items) != 1 || issues.Items[0].Values[4] != "1" {
		t.Fatal("Excel 错误行无法定位")
	}
	b.call("POST", base(changedAgain.ID)+"/action", p.ExchangeAction{Action: "trash", Revision: changedAgain.Revision}, nil, 200)
	b.call("GET", base(changedAgain.ID)+"/issues", nil, nil, 404)
	var history p.ExchangeHistory
	b.call("GET", "/v1/exchange/history?job="+changed.ID, nil, &history, 200)
	if history.Total != 1 || strings.Contains(history.Items[0].After, "updated@example.test") || !slices.Contains(history.Items[0].Fields, "email") {
		t.Fatalf("变动记录或脱敏失效 %+v", history)
	}
	q := p.ExchangePlan{Resource: "users", Format: "xlsx", Keyword: "已修改", Sort: "name", Columns: []p.ExchangeColumn{{Key: "name", Header: "本人姓名"}, {Key: "email", Header: "脱敏邮箱", Transform: "email"}, {Key: "unit", Header: "部门"}}}
	reject := q
	reject.Sort = "name,phone_key"
	b.call("POST", "/v1/exchange/preview", reject, nil, 400)
	var sql p.ExchangePreview
	b.call("POST", "/v1/exchange/preview", q, &sql, 200)
	if strings.Contains(sql.SQL, q.Keyword) || strings.Contains(sql.SQL, "phone_key") {
		t.Fatal("预览泄露实际值")
	}
	var layout p.ExchangeLayout
	b.call("PUT", "/v1/exchange/layouts/daily", p.ExchangeLayout{Key: "daily", Name: "每日用户", Plan: q}, &layout, 200)
	b.call("GET", "/v1/exchange", nil, &catalog, 200)
	if len(catalog.Layouts) != 1 || catalog.Layouts[0].Plan.Keyword != q.Keyword {
		t.Fatal("模板回读异常")
	}
	b.call("DELETE", "/v1/exchange/layouts/daily", p.Revision{Revision: layout.Revision}, nil, 200)
	var job p.ExchangeJob
	b.call("POST", "/v1/exchange/jobs", p.ExchangeRequest{Kind: "export", Plan: q, Hours: 1}, &job, 200)
	b.call("GET", base(job.ID)+"/part", nil, nil, 404)
	runExchange(ctx, app)
	job = fetch(job.ID)
	if job.State != "completed" || job.Done != 1 || job.ExpiresAt != now+3600 {
		t.Fatalf("导出失败 %+v", job)
	}
	b.call("GET", base(job.ID)+"/part", nil, &file, 200)
	if fmt.Sprintf("%x", sha256.Sum256(file.Data)) != job.ResultDigest {
		t.Fatal("输出摘要错误")
	}
	report, e := exchange.Read("xlsx", file.Data, func(row exchange.Row) error {
		if !slices.Equal(row.Values, []string{"已修改", "u***@example.test", "branch"}) {
			t.Fatalf("导出值或权限不符 %+v", row)
		}
		return nil
	})
	if e != nil || report.Rows != 1 {
		t.Fatal("导出文件错误", e)
	}
	action := func(op string) {
		t.Helper()
		b.call("POST", base(job.ID)+"/action", p.ExchangeAction{Action: op, Revision: job.Revision}, nil, 200)
		job = fetch(job.ID)
	}
	action("archive")
	action("trash")
	b.call("GET", base(job.ID)+"/part", nil, nil, 404)
	action("restore")
	if job.View != "archive" {
		t.Fatal("恢复后目录不符")
	}
	action("restore")
	other.call("GET", base(job.ID)+"/part", nil, nil, 403)
	b.call("PUT", "/v1/exchange/retention", p.ExchangeRetention{Kind: "export", Resource: "users", State: "completed", ArchiveDays: 2, TrashDays: 3, PurgeDays: 2}, nil, 200)
	var interrupted p.ExchangeJob
	b.call("POST", "/v1/exchange/jobs", p.ExchangeRequest{Kind: "export", Plan: q}, &interrupted, 200)
	b.call("DELETE", "/v1/session", nil, nil, 200)
	runExchange(ctx, app)
	if fetch(interrupted.ID).State != "failed" {
		t.Fatal("退出登录后仍然执行导出")
	}
	now += 2*86400 + 1
	runExchange(ctx, app)
	job = fetch(job.ID)
	if job.View != "archive" || job.ResultSize != 0 {
		t.Fatal("归档或文件过期失败")
	}
	now += 86400
	runExchange(ctx, app)
	if fetch(job.ID).View != "trash" {
		t.Fatal("未执行回收规则")
	}
	now += 2 * 86400
	runExchange(ctx, app)
	if e := app.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM kit_exchange_jobs WHERE id=?", job.ID).Scan(&count); e != nil || count != 0 {
		t.Fatal("未执行清理规则")
	}
	if fetch(real.ID).View != "active" {
		t.Fatal("清理了未指定规则的数据集")
	}
	if e := app.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM kit_exchange_parts").Scan(&count); e != nil || count != 0 {
		t.Fatal("临时分片未清除")
	}
}
