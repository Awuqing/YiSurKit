package platform

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/Awuqing/YiSurKit/server/pkg/access"
	"github.com/Awuqing/YiSurKit/server/pkg/exchange"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/secret"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func init() {
	registerModule(moduleSpec{Key: "exchange", Title: "数据交换", Description: "按模板导入和导出数据，核对错误记录", Menus: []p.Menu{
		moduleMenu("exchange", "kit_resources", "数据交换", "Data exchange", "owner", 65),
	}, Routes: []route{
		endpoint("ExchangeCatalog", "GET", "/exchange", "owner", "可用数据集、字段、模板及保留规则", exchangeCatalog),
		endpoint("ExchangeSample", "POST", "/exchange/sample", "owner", "下载导入样表", exchangeSample),
		endpoint("ExchangePreview", "POST", "/exchange/preview", "owner", "预览受控导出查询", exchangePreview),
		endpoint("SaveExchangeLayout", "PUT", "/exchange/layouts/{key}", "owner", "保存导出模板", saveExchangeLayout),
		endpoint("DeleteExchangeLayout", "DELETE", "/exchange/layouts/{key}", "owner", "移除导出模板", deleteExchangeLayout),
		endpoint("ExchangeCreate", "POST", "/exchange/jobs", "owner", "创建导入或导出任务", exchangeCreate),
		endpoint("ExchangeJobs", "GET", "/exchange/jobs", "owner", "查看数据交换进度和历史", exchangeJobs),
		endpoint("ExchangeUpload", "PUT", "/exchange/jobs/{id}/part", "owner", "上传源文件分片", exchangeUpload),
		endpoint("ExchangeHeaders", "POST", "/exchange/jobs/{id}/columns", "owner", "校验源文件并识别字段", exchangeHeaders),
		endpoint("ExchangeSubmit", "POST", "/exchange/jobs/{id}/submit", "owner", "按映射提交导入或校验", exchangeSubmit),
		endpoint("ExchangeIssues", "GET", "/exchange/jobs/{id}/issues", "owner", "按原映射核对可修正的导入错误", exchangeIssues),
		endpoint("ExchangeDownload", "GET", "/exchange/jobs/{id}/part", "owner", "复核授权后下载结果或错误报告", exchangeDownload),
		endpoint("ExchangeAction", "POST", "/exchange/jobs/{id}/action", "owner", "取消、归档、回收、恢复或彻底清理", exchangeAction),
		endpoint("ExchangeHistory", "GET", "/exchange/history", "owner", "查询脱敏后的变更历史", exchangeHistory),
		endpoint("ExchangeRetention", "PUT", "/exchange/retention", "owner", "设置数据交换留存规则", exchangeRetention),
	}, Setup: setupExchange, Worker: runExchange})
}

const exchangeSchema = `CREATE TABLE kit_exchange_jobs (
 id VARCHAR(64) PRIMARY KEY, actor VARCHAR(128) NOT NULL, job_kind VARCHAR(16) NOT NULL, resource_key VARCHAR(16) NOT NULL,
 format_key VARCHAR(12) NOT NULL, job_state VARCHAR(16) NOT NULL, view_key VARCHAR(16) NOT NULL DEFAULT 'active',
 prior_view VARCHAR(16) NOT NULL DEFAULT 'active', check_only INTEGER NOT NULL DEFAULT 0,
 created_at BIGINT NOT NULL, started_at BIGINT NOT NULL DEFAULT 0, ended_at BIGINT NOT NULL DEFAULT 0, expires_at BIGINT NOT NULL,
 changed_at BIGINT NOT NULL, total_rows INTEGER NOT NULL DEFAULT 0, done_rows INTEGER NOT NULL DEFAULT 0,
 skip_rows INTEGER NOT NULL DEFAULT 0,error_rows INTEGER NOT NULL DEFAULT 0,failure VARCHAR(128) NOT NULL DEFAULT '',
 result_size BIGINT NOT NULL DEFAULT 0,result_digest VARCHAR(64) NOT NULL DEFAULT '',revision BIGINT NOT NULL DEFAULT 1,
 sealed_spec TEXT NOT NULL
);
CREATE INDEX kit_exchange_queue ON kit_exchange_jobs(job_state,created_at);
CREATE INDEX kit_exchange_actor ON kit_exchange_jobs(actor,view_key,created_at);
CREATE INDEX kit_exchange_expiry ON kit_exchange_jobs(expires_at);
CREATE TABLE kit_exchange_parts(
 job_id VARCHAR(64) NOT NULL, part_kind VARCHAR(8) NOT NULL, part_index INTEGER NOT NULL,
 sealed_bytes TEXT NOT NULL, PRIMARY KEY(job_id,part_kind,part_index),FOREIGN KEY(job_id) REFERENCES kit_exchange_jobs(id) ON DELETE CASCADE
);
CREATE TABLE kit_exchange_layouts(
 layout_key VARCHAR(64) PRIMARY KEY,title VARCHAR(96) NOT NULL,revision BIGINT NOT NULL,sealed_plan TEXT NOT NULL
);
CREATE TABLE kit_exchange_events(
 id VARCHAR(64) PRIMARY KEY,job_id VARCHAR(64) NOT NULL,actor VARCHAR(128) NOT NULL,
 action_key VARCHAR(32) NOT NULL,target_id VARCHAR(128) NOT NULL,
 old_value TEXT NOT NULL,new_value TEXT NOT NULL,field_keys TEXT NOT NULL,created_at BIGINT NOT NULL
);
CREATE INDEX kit_exchange_history ON kit_exchange_events(job_id,created_at);
CREATE INDEX kit_exchange_target ON kit_exchange_events(target_id,created_at);
CREATE TABLE kit_exchange_retention(
 job_kind VARCHAR(16) NOT NULL,resource_key VARCHAR(16) NOT NULL,job_state VARCHAR(16) NOT NULL,
 archive_days INTEGER NOT NULL,trash_days INTEGER NOT NULL,purge_days INTEGER NOT NULL,revision BIGINT NOT NULL,
 PRIMARY KEY(job_kind,resource_key,job_state)
);`

type exchangeStore struct {
	cleanupAt atomic.Int64
	*Server
	box *secret.Box
}

func setupExchange(ctx context.Context, s *Server) error {
	box, err := secret.New(s.auth.Secret, "exchange")
	if err != nil {
		return err
	}
	schema := exchangeSchema
	if storage.DialectFor(s.db) == storage.MySQL {
		schema = strings.Replace(schema, "sealed_bytes TEXT", "sealed_bytes MEDIUMTEXT", 1)
	}
	if err = migrateModule(ctx, s, "exchange", schema); err != nil {
		return err
	}
	s.modules["exchange"] = &exchangeStore{Server: s, box: box}
	return nil
}
func (s *Server) exchange() *exchangeStore { x, _ := s.modules["exchange"].(*exchangeStore); return x }

// 除所有者权限外，还复核当前数据集的读取范围和导出字段。工作任务只记录会话引用。
func exchangeAccess(a access.Principal, resource, kind string, cols []p.ExchangeColumn) (string, error) {
	read := resource + ".read"
	if len(exchange.Fields(resource)) == 0 || !a.Allowed("owner") || !a.Allowed(read) || kind == "import" && resource == "units" && !a.Allowed("units.write") {
		return "", denied
	}
	if resource == "users" {
		for _, f := range a.Fields() {
			for _, col := range cols {
				if col.Key == f.Field && (kind == "export" && (!f.Export || f.Mode == "hidden") || kind == "import" && !f.Editable) {
					return "", denied
				}
			}
		}
	}
	return identity.Digest(encoded([]any{a.User.ID, a.Role.Key, a.User.Unit, a.EffectiveScope(read), a.Fields()})), nil
}
func exchangeCatalog(c *request, _ p.Empty) (p.ExchangeCatalog, error) {
	x := c.s.exchange()
	out := p.ExchangeCatalog{Users: exchange.Fields("users"), Units: exchange.Fields("units")}
	var err error
	out.Layouts, err = storage.List(c.ctx(), x.db, "SELECT layout_key,title,revision,sealed_plan FROM kit_exchange_layouts ORDER BY layout_key", nil, func(row scanner) (v p.ExchangeLayout, e error) {
		var raw string
		if e = row.Scan(&v.Key, &v.Name, &v.Revision, &raw); e != nil {
			return
		}
		body, err := x.box.Open(raw, "layout/"+v.Key)
		if err != nil {
			return v, err
		}
		e = json.Unmarshal(body, &v.Plan)
		return
	})
	if err != nil {
		return out, err
	}
	out.Policies, err = x.policies(c.ctx(), x.db)
	return out, err
}
func exchangeSample(c *request, in p.ExchangeSample) (p.ExchangePart, error) {
	var out p.ExchangePart
	if !exchange.Format(in.Format) || len(exchange.Fields(in.Resource)) == 0 {
		return out, bad("format")
	}
	if _, e := exchangeAccess(c.actor, in.Resource, "import", nil); e != nil {
		return out, e
	}
	var headers []string
	for _, f := range exchange.Fields(in.Resource) {
		if f.Import {
			headers = append(headers, f.Label)
		}
	}
	var buf bytes.Buffer
	err := exchange.Write(&buf, in.Format, headers, func(emit func([]string) error) error {
		if in.Format == "json" {
			return emit(make([]string, len(headers)))
		}
		return nil
	})
	out.Data = buf.Bytes()
	return out, err
}
func exchangePreview(c *request, in p.ExchangePlan) (p.ExchangePreview, error) {
	q, _, err := exportQuery(c.actor, in)
	return p.ExchangePreview{SQL: q}, err
}
func saveExchangeLayout(c *request, in p.ExchangeLayout) (p.ExchangeLayout, error) {
	if !validKey(in.Key) || in.Key != c.path("key") || !textOK(in.Name, 80) || in.Revision < 0 {
		return in, bad("layout")
	}
	return mutate(c, nil, in.Key, func(tx *sql.Tx) (p.ExchangeLayout, error) {
		if _, _, e := exportQuery(c.actor, in.Plan); e != nil {
			return in, e
		}
		raw, err := c.s.exchange().box.Seal([]byte(encoded(in.Plan)), "layout/"+in.Key)
		if err != nil {
			return in, err
		}
		if in.Revision == 0 {
			var count int
			if err = tx.QueryRowContext(c.ctx(), "SELECT COUNT(*) FROM kit_exchange_layouts").Scan(&count); err != nil {
				return in, err
			}
			if count >= 100 {
				return in, limited
			}
			err = revisionUpdated(tx.ExecContext(c.ctx(), "INSERT INTO kit_exchange_layouts(layout_key,title,sealed_plan,revision) VALUES(?,?,?,1)", in.Key, in.Name, raw))
		} else {
			err = revisionUpdated(tx.ExecContext(c.ctx(), "UPDATE kit_exchange_layouts SET title=?,sealed_plan=?,revision=revision+1 WHERE layout_key=? AND revision=?", in.Name, raw, in.Key, in.Revision))
		}
		in.Revision++
		return in, err
	})
}
func deleteExchangeLayout(c *request, in p.Revision) (p.Empty, error) {
	k := c.path("key")
	return mutate(c, nil, k, func(tx *sql.Tx) (p.Empty, error) {
		return p.Empty{}, revisionUpdated(tx.ExecContext(c.ctx(), "DELETE FROM kit_exchange_layouts WHERE layout_key=? AND revision=?", k, in.Revision))
	})
}

func exchangeFailure(err error) error {
	if errors.Is(err, exchange.ErrFields) || errors.Is(err, exchange.ErrLimit) || errors.Is(err, exchange.ErrFormat) {
		return fail(422, "exchange_input", err.Error())
	}
	return err
}

func validExchangeKind(v string) bool { return v == "import" || v == "export" }
func exchangeFinished(v string) bool {
	return slices.Contains([]string{"completed", "partial", "failed", "cancelled"}, v)
}
