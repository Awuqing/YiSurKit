package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/secret"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func init() {
	registerModule(moduleSpec{Key: "tenants", Title: "租户管理", PlatformOnly: true,
		Menus: []p.Menu{moduleMenu("tenants", "kit_access", "租户管理", "Tenants", "owner", 70)},
		Routes: []route{
			endpoint("Tenants", "GET", "/tenants", "owner", "租户列表", listTenants),
			endpoint("SaveTenant", "PUT", "/tenants/{key}", "owner", "开通租户或调整授权", saveTenant),
			endpoint("TenantUsage", "GET", "/tenants/{key}/usage", "owner", "用量与活跃情况", tenantUsage),
			endpoint("TenantPlans", "GET", "/tenant-plans", "owner", "套餐与可授权模块", tenantPlans),
			endpoint("SaveTenantPlan", "PUT", "/tenant-plans/{key}", "owner", "保存套餐", saveTenantPlan),
			endpoint("TenantSnapshots", "GET", "/tenants/{key}/snapshots", "owner", "租户备份清单", tenantSnapshots),
			endpoint("BackupTenant", "POST", "/tenants/{key}/snapshots", "owner", "创建并校验备份", backupTenant),
			endpoint("RestoreTenant", "POST", "/tenants/{key}/snapshots/{id}/restore", "owner", "校验并恢复到新实例", restoreTenant),
		}, Setup: func(ctx context.Context, s *Server) error {
			if err := migrateModule(ctx, s, "tenants", tenantSchema); err != nil {
				return err
			}
			box, err := secret.New(s.auth.Secret, "tenant-registry")
			if err != nil {
				return err
			}
			base, err := filepath.Abs(s.cfg.DataDir)
			if err != nil {
				return err
			}
			s.tenants = &tenantManager{platform: s, box: box, root: filepath.Join(base, "tenants")}
			return nil
		}})
}

const tenantSchema = `
CREATE TABLE kit_tenant_plans(
 plan_key VARCHAR(40) PRIMARY KEY,name VARCHAR(120) NOT NULL,features TEXT NOT NULL,quotas TEXT NOT NULL,
 enabled INTEGER NOT NULL,revision BIGINT NOT NULL
);
CREATE TABLE kit_tenants(
 tenant_key VARCHAR(40) PRIMARY KEY,name VARCHAR(120) NOT NULL,admin_hint VARCHAR(32) NOT NULL,
 driver VARCHAR(16) NOT NULL,state VARCHAR(24) NOT NULL,plan_key VARCHAR(40) NOT NULL,quotas TEXT NOT NULL,
 features TEXT NOT NULL,expires_at BIGINT NOT NULL,created_at BIGINT NOT NULL,revision BIGINT NOT NULL,
 instance_id VARCHAR(64) NOT NULL UNIQUE,store_id VARCHAR(64) NOT NULL,db_ref VARCHAR(40) NOT NULL,
 private_data TEXT NOT NULL,request_day BIGINT NOT NULL DEFAULT 0,requests BIGINT NOT NULL DEFAULT 0,
 maintenance VARCHAR(64) NOT NULL DEFAULT '',next_task BIGINT NOT NULL DEFAULT 0
);
CREATE INDEX kit_tenants_due ON kit_tenants(state,next_task);
CREATE TABLE kit_tenant_snapshots(
 id VARCHAR(64) PRIMARY KEY, tenant_key VARCHAR(40) NOT NULL,created_at BIGINT NOT NULL,total_bytes BIGINT NOT NULL,
 digest VARCHAR(128) NOT NULL,driver VARCHAR(16) NOT NULL,signature VARCHAR(128) NOT NULL,
 FOREIGN KEY(tenant_key) REFERENCES kit_tenants(tenant_key)
);
CREATE INDEX kit_tenant_snapshots_created ON kit_tenant_snapshots(tenant_key,created_at);
`

type tenantRecord struct {
	p.Tenant
	instance, store, ref, sealed, maintenance string
	day                                       int64
}

const selectTenant = "SELECT tenant_key,name,admin_hint,driver,state,plan_key,quotas,features,expires_at,created_at,revision,requests,request_day,instance_id,store_id,db_ref,private_data,maintenance FROM kit_tenants"

func scanTenant(row scanner) (r tenantRecord, err error) {
	var limits, modules string
	err = row.Scan(&r.Key, &r.Name, &r.Admin, &r.Driver, &r.State, &r.Plan, &limits, &modules, &r.ExpiresAt, &r.CreatedAt, &r.Revision, &r.Requests, &r.day, &r.instance, &r.store, &r.ref, &r.sealed, &r.maintenance)
	if err == nil {
		err = json.Unmarshal([]byte(limits), &r.Limits)
	}
	if err == nil {
		err = json.Unmarshal([]byte(modules), &r.Modules)
	}
	return
}
func (r tenantRecord) view(now int64) p.Tenant {
	if r.day != now/86400 {
		r.Requests = 0
	}
	if r.State == "active" && r.ExpiresAt > 0 && r.ExpiresAt <= now {
		r.State = "expired"
	}
	return r.Tenant
}
func (m *tenantManager) record(ctx context.Context, key string) (tenantRecord, error) {
	if !tenantPattern.MatchString(key) {
		return tenantRecord{}, missing
	}
	return scanTenant(m.platform.db.QueryRowContext(ctx, selectTenant+" WHERE tenant_key=?", key))
}
func listTenants(c *request, in p.Page) (out p.Tenants, err error) {
	out.Items, out.Total, err = page(c, in, selectTenant+" ORDER BY created_at DESC,tenant_key", nil, func(row scanner) (p.Tenant, error) { r, e := scanTenant(row); return r.view(c.now()), e })
	return
}

const selectPlan = "SELECT plan_key,name,features,quotas,enabled,revision FROM kit_tenant_plans"

func scanPlan(row scanner) (v p.TenantPlan, err error) {
	var features, limits string
	err = row.Scan(&v.Key, &v.Name, &features, &limits, &v.Enabled, &v.Revision)
	if err == nil {
		err = json.Unmarshal([]byte(features), &v.Modules)
	}
	if err == nil {
		err = json.Unmarshal([]byte(limits), &v.Limits)
	}
	return
}
func (s *Server) moduleList(tenant bool) []p.ModuleInfo {
	list := []p.ModuleInfo{}
	for _, m := range moduleSpecs {
		if (tenant || s.cfg.Mode != Platform) && m.PlatformOnly || tenant && !s.cfg.active[m.Key] {
			continue
		}
		list = append(list, p.ModuleInfo{Key: m.Key, Name: m.Title, Enabled: s.cfg.active[m.Key], Dependencies: append([]string{}, m.Dependencies...), Version: m.Version, Routes: len(m.Routes)})
	}
	return list
}
func tenantPlans(c *request, _ p.Empty) (out p.TenantPlans, err error) {
	out.Modules = c.s.moduleList(true)
	out.Items, err = storage.List(c.ctx(), c.s.db, selectPlan+" ORDER BY plan_key", nil, scanPlan)
	return
}
func (s *Server) tenantFeatures(features []string, limits p.TenantLimits) ([]string, error) {
	if limits.Storage < 0 || limits.DailyRequests < 0 || limits.Users < 0 || limits.Concurrency < 0 || limits.Jobs < 0 || limits.Concurrency > 2048 || limits.Jobs > 64 {
		return nil, bad("limits")
	}
	available := s.moduleList(true)
	if features == nil {
		features = []string{}
		for _, v := range available {
			features = append(features, v.Key)
		}
	}
	slices.Sort(features)
	for _, key := range features {
		i := slices.IndexFunc(available, func(x p.ModuleInfo) bool { return x.Key == key })
		if i < 0 {
			return nil, bad("modules")
		}
		for _, d := range available[i].Dependencies {
			if !slices.Contains(features, d) {
				return nil, fail(400, "module_required", "请同时选择依赖的模块 "+d)
			}
		}
	}
	return slices.Compact(features), nil
}
func saveTenantPlan(c *request, in p.TenantPlan) (p.TenantPlan, error) {
	if !tenantPattern.MatchString(in.Key) || in.Key != c.path("key") || !textOK(in.Name, 100) || in.Revision < 0 {
		return p.TenantPlan{}, bad("plan")
	}
	var err error
	if in.Modules, err = c.s.tenantFeatures(in.Modules, in.Limits); err != nil {
		return p.TenantPlan{}, err
	}
	return mutate(c, in, in.Key, func(tx *sql.Tx) (p.TenantPlan, error) {
		var err error
		if in.Revision == 0 {
			err = revisionUpdated(tx.ExecContext(c.ctx(), "INSERT INTO kit_tenant_plans(plan_key,name,features,quotas,enabled,revision) VALUES(?,?,?,?,?,1)", in.Key, in.Name, encoded(in.Modules), encoded(in.Limits), in.Enabled))
		} else {
			err = revisionUpdated(tx.ExecContext(c.ctx(), "UPDATE kit_tenant_plans SET name=?,features=?,quotas=?,enabled=?,revision=revision+1 WHERE plan_key=? AND revision=?", in.Name, encoded(in.Modules), encoded(in.Limits), in.Enabled, in.Key, in.Revision))
		}
		in.Revision++
		return in, err
	})
}
func saveTenant(c *request, in p.TenantChange) (p.Tenant, error) {
	var zero p.Tenant
	if !tenantPattern.MatchString(in.Key) || in.Key != c.path("key") || !textOK(in.Name, 100) || in.Revision < 0 || in.ExpiresAt < 0 {
		return zero, bad("tenant")
	}
	if in.State == "" {
		in.State = "active"
	}
	if in.Driver == "" {
		in.Driver = "sqlite"
	}
	if !slices.Contains([]string{"sqlite", "mysql", "postgres"}, in.Driver) || !slices.Contains([]string{"active", "disabled", "frozen", "closed"}, in.State) {
		return zero, bad("tenant")
	}
	if in.Revision == 0 && (!identity.ValidPhone(in.AdminPhone) || in.State == "closed") || in.Revision != 0 && in.AdminPhone != "" {
		return zero, bad("phone")
	}
	manager := c.s.tenants
	gate := manager.gate(in.Key)
	gate.mu.Lock()
	defer gate.mu.Unlock()
	rec, err := mutate(c, in, in.Key, func(tx *sql.Tx) (tenantRecord, error) {
		var v tenantRecord
		if in.Plan != "" {
			plan, err := scanPlan(tx.QueryRowContext(c.ctx(), selectPlan+" WHERE plan_key=? AND enabled=1", in.Plan))
			if err != nil {
				return v, err
			}
			in.Limits, in.Modules = plan.Limits, plan.Modules
		}
		var err error
		if in.Modules, err = c.s.tenantFeatures(in.Modules, in.Limits); err != nil {
			return v, err
		}
		if in.Revision == 0 {
			v.instance, v.store = random(20), random(18)
			v.sealed, err = manager.box.Seal([]byte(in.AdminPhone), in.Key+"/"+v.instance)
			if err != nil {
				return v, err
			}
			if in.Driver != "sqlite" && manager.dsn(in.Key, "") == "" {
				return v, fail(400, "tenant_database", "请先为此租户配置独立的空数据库")
			}
			err = revisionUpdated(tx.ExecContext(c.ctx(), `INSERT INTO kit_tenants(tenant_key,name,admin_hint,driver,state,plan_key,quotas,features,expires_at,created_at,revision,instance_id,store_id,db_ref,private_data) VALUES(?,?,?,?,'provisioning',?,?,?,?,?,1,?,?,'',?)`, in.Key, in.Name, identity.Mask(in.AdminPhone), in.Driver, in.Plan, encoded(in.Limits), encoded(in.Modules), in.ExpiresAt, c.now(), v.instance, v.store, v.sealed))
		} else {
			v, err = scanTenant(tx.QueryRowContext(c.ctx(), selectTenant+" WHERE tenant_key=?"+lockRow(c.s.db), in.Key))
			if err != nil {
				return v, err
			}
			if v.State == "closed" || v.Driver != in.Driver || v.Revision != in.Revision || v.maintenance != "" || v.State == "provisioning" {
				return v, conflict
			}
			state := in.State
			if v.State == "failed" && state != "closed" {
				state = "provisioning"
			}
			err = revisionUpdated(tx.ExecContext(c.ctx(), `UPDATE kit_tenants SET name=?,state=?,plan_key=?,quotas=?,features=?,expires_at=?,revision=revision+1,next_task=0 WHERE tenant_key=? AND revision=?`, in.Name, state, in.Plan, encoded(in.Limits), encoded(in.Modules), in.ExpiresAt, in.Key, in.Revision))
		}
		if err != nil {
			return v, err
		}
		return scanTenant(tx.QueryRowContext(c.ctx(), selectTenant+" WHERE tenant_key=?", in.Key))
	})
	if err != nil {
		return zero, err
	}
	gate.reset()
	if rec.State == "provisioning" {
		child, openErr := manager.open(c.ctx(), rec, true)
		state := in.State
		if openErr != nil {
			state = "failed"
		} else {
			defer child.Close()
		}
		// 即使发起请求的浏览器已断开，也要结束开通状态。
		if err = revisionUpdated(c.s.db.ExecContext(context.WithoutCancel(c.ctx()), "UPDATE kit_tenants SET state=? WHERE tenant_key=? AND revision=? AND state='provisioning'", state, in.Key, rec.Revision)); err != nil {
			return zero, err
		}
		if openErr != nil {
			return zero, fail(409, "tenant_provision", "开通失败，请检查独立空库、模块配置和目录权限后重试")
		}
		rec.State = state
	}
	return rec.view(c.now()), nil
}
func tenantUsage(c *request, _ p.Empty) (out p.TenantUsage, err error) {
	m := c.s.tenants
	r, e := m.record(c.ctx(), c.path("key"))
	if e != nil {
		return out, e
	}
	if r.State == "failed" || r.State == "provisioning" || r.State == "closed" {
		return out, conflict
	}
	g := m.gate(r.Key)
	g.mu.Lock()
	defer g.mu.Unlock()
	if r, e = m.record(c.ctx(), r.Key); e != nil || r.maintenance != "" {
		return out, conflict
	}
	s, e := g.load(c.ctx(), m, r)
	if e != nil {
		return out, e
	}
	out.Requests = r.view(c.now()).Requests
	err = s.db.QueryRowContext(c.ctx(), `SELECT (SELECT COUNT(*) FROM users),(SELECT COALESCE(SUM(size),0) FROM kit_files),(SELECT COUNT(*) FROM kit_login_log WHERE result='success'),(SELECT COUNT(*) FROM kit_tasks WHERE enabled=1)`).Scan(&out.Users, &out.Storage, &out.Logins, &out.Tasks)
	return
}
func (m *tenantManager) dsn(key, ref string) string {
	suffix := ""
	if ref != "" {
		suffix = "_RESTORE_" + strings.ToUpper(ref)
	}
	return m.platform.env("TENANT_" + strings.ToUpper(key) + "_SQL_DSN" + suffix)
}

var errTenantUnavailable = fail(503, "tenant_unavailable", "租户服务暂不可用")
var errTenantSuspended = fail(403, "tenant_suspended", "租户已停用或授权已到期，请联系管理员")
var errTenantQuota = fail(429, "tenant_quota", "今日接口调用量已达上限")
