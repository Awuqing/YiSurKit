package platform

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"hash/fnv"
	"image/png"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	_ "time/tzdata"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/secret"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func init() {
	registerModule(moduleSpec{Key: "controls", Title: "站点与配置", Description: "维护站点外观、开放时间和访问策略", Menus: []p.Menu{moduleMenu("controls", "kit_resources", "站点设置", "Site settings", "owner", 33)},
		Routes: []route{
			endpoint("PublicSite", "GET", "/site", "public", "登录页品牌和维护公告", publicSite),
			endpoint("ConfigStatus", "GET", "/site/status", "owner", "查看各实例的配置生效状态", configStatus),
			endpoint("SiteControls", "GET", "/site/controls", "owner", "查看站点运行配置", getSite),
			endpoint("SaveSiteControls", "PUT", "/site/controls", "owner", "保存站点运行配置", saveSite),
			endpoint("SiteFeatures", "GET", "/site/features", "session", "当前界面偏好和启用的功能", siteFeatures),
			endpoint("SavePreferences", "PUT", "/site/preferences", "session", "保存个人偏好", savePreferences),
			endpoint("ConfigHistory", "GET", "/site/history", "owner", "配置和字典变更记录", configHistory),
			endpoint("ConfigDiff", "GET", "/site/history/{id}", "owner", "对比修改前后内容", configDiff),
			endpoint("RestoreConfig", "POST", "/site/history/{id}", "owner", "从指定版本恢复配置", restoreConfig),
			endpoint("DictionaryTree", "GET", "/site/dictionaries/{key}", "settings.read", "查看字典层级和顺序", dictionaryTree),
			endpoint("SaveDictionaryTree", "PUT", "/site/dictionaries/{key}", "settings.write", "保存字典层级和顺序", saveDictionaryTree),
		}, Setup: setupControls, Worker: refreshControls})
}

const controlSchema = `CREATE TABLE kit_site(
 id INTEGER PRIMARY KEY,payload TEXT NOT NULL,revision BIGINT NOT NULL
);
CREATE TABLE kit_preferences(
 user_id VARCHAR(128) PRIMARY KEY,payload TEXT NOT NULL,revision BIGINT NOT NULL,
 FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE
);
CREATE TABLE kit_config_log(
 id VARCHAR(64) PRIMARY KEY,kind VARCHAR(64) NOT NULL,config_key VARCHAR(64) NOT NULL,action VARCHAR(64) NOT NULL,
 revision BIGINT NOT NULL,actor VARCHAR(128) NOT NULL,created_at BIGINT NOT NULL,
 previous_data MEDIUMTEXT NOT NULL,updated_data MEDIUMTEXT NOT NULL
);
CREATE INDEX kit_config_timeline ON kit_config_log(kind,config_key,created_at);
CREATE TABLE kit_dictionary_meta(
 config_key VARCHAR(64) PRIMARY KEY,payload MEDIUMTEXT NOT NULL
);`

type runtimeControls struct {
	node      string
	heartbeat atomic.Int64
	current   atomic.Pointer[p.SiteControls]
	checked   atomic.Int64
	mu        sync.Mutex
	box       *secret.Box
}

func (s *Server) controls() *runtimeControls {
	x, _ := s.modules["controls"].(*runtimeControls)
	return x
}
func setupControls(ctx context.Context, s *Server) error {
	schema := controlSchema
	if storage.DialectFor(s.db) != storage.MySQL {
		schema = strings.ReplaceAll(schema, "MEDIUMTEXT", "TEXT")
	}
	if err := migrateModule(ctx, s, "controls", schema, controlStatusSchema); err != nil {
		return err
	}
	box, err := secret.New(s.auth.Secret, "site-history")
	if err != nil {
		return err
	}
	s.modules["controls"] = &runtimeControls{box: box, node: random(9)}
	return s.observeControls(ctx)
}
func loadSite(ctx context.Context, db reader) (p.SiteControls, error) {
	var raw string
	var v p.SiteControls
	err := db.QueryRowContext(ctx, "SELECT payload FROM kit_site WHERE id=1").Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return p.SiteControls{Brand: p.Brand{Name: "YiSurKit", Language: "zh-CN", Primary: "#0052d9"}, Flags: []p.Rollout{}, Rules: []p.NavigationRule{}, Words: []p.Translation{}, Maintenance: p.Downtime{Users: []string{}}}, nil
	}
	if err != nil {
		return v, err
	}
	err = json.Unmarshal([]byte(raw), &v)
	return v, err
}

// 只缓存成功读取的快照；事务内核对新版本时避免切换连接或暴露未提交的配置。
func (s *Server) readControls(ctx context.Context, db reader, force bool) (*p.SiteControls, error) {
	x := s.controls()
	if x == nil {
		return nil, nil
	}
	if db != s.db {
		var n int64
		if err := db.QueryRowContext(ctx, "SELECT COALESCE(MAX(revision),0) FROM kit_site").Scan(&n); err != nil {
			return nil, err
		}
		if v := x.current.Load(); v != nil && v.Revision == n {
			return v, nil
		}
		v, err := loadSite(ctx, db)
		return &v, err
	}
	now := s.now()
	if !force && x.checked.Load() == now && x.current.Load() != nil {
		return x.current.Load(), nil
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if !force && x.checked.Load() == now && x.current.Load() != nil {
		return x.current.Load(), nil
	}
	v, err := loadSite(ctx, db)
	if err != nil {
		return nil, err
	}
	x.current.Store(&v)
	x.checked.Store(now)
	return &v, nil
}
func notice(d p.Downtime, now int64) string {
	if d.Enabled && now >= d.Start && (d.End == 0 || now < d.End) {
		return d.Message
	}
	return ""
}
func publicSite(c *request, _ p.Empty) (p.PublicSite, error) {
	v, err := c.s.readControls(c.ctx(), c.s.db, false)
	if err != nil {
		return p.PublicSite{}, err
	}
	return p.PublicSite{Brand: v.Brand, Revision: v.Revision, Maintenance: notice(v.Maintenance, c.now())}, nil
}
func getSite(c *request, _ p.Empty) (p.SiteControls, error) {
	return loadSite(c.ctx(), c.s.db)
}
func validLogo(value string) bool {
	if value == "" {
		return true
	}
	if len(value) > 40000 || !strings.HasPrefix(value, "data:image/png;base64,") {
		return false
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(value, "data:image/png;base64,"))
	if err != nil {
		return false
	}
	v, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || v.Height > 512 || v.Width > 512 {
		return false
	}
	_, err = png.Decode(bytes.NewReader(data))
	return err == nil
}
func checkControls(c *request, tx *sql.Tx, v p.SiteControls) error {
	b := v.Brand
	if !textOK(b.Name, 40) || !validLogo(b.Logo) || !validLogo(b.Favicon) || b.Greeting != "" && !textOK(b.Greeting, 128) || b.Copyright != "" && !textOK(b.Copyright, 120) || !slices.Contains([]string{"zh-CN", "en-US"}, b.Language) || !slices.Contains([]string{"#0052d9", "#006b59", "#6532a8", "#a12835", "#904800"}, b.Primary) {
		return bad("brand")
	}
	d := v.Maintenance
	if d.Start < 0 || d.End < 0 || d.End != 0 && d.End <= d.Start || len(d.Users) > 100 || d.Enabled && !textOK(d.Message, 220) || len(v.Flags) > 100 || len(v.Rules) > 120 || len(v.Words) > 150 || len(encoded(v)) > 60000 {
		return bad("site")
	}
	seen := map[string]bool{}
	for _, w := range v.Words {
		if !validKey(w.Key) || seen[w.Key] || !textOK(w.Chinese, 128) || !textOK(w.English, 128) {
			return bad("translation")
		}
		seen[w.Key] = true
	}
	menus, err := allMenus(c.ctx(), tx)
	if err != nil {
		return err
	}
	for _, r := range v.Rules {
		i := slices.IndexFunc(menus, func(m p.Menu) bool { return m.Key == r.Key && m.Component != "" })
		if i < 0 || seen["menu/"+r.Key] || r.Key == "controls" || r.Key == "menus" || r.Key == "roles" {
			return bad("navigation")
		}
		seen["menu/"+r.Key] = true
		if r.External != "" {
			link, err := url.Parse(r.External)
			if err != nil || len(r.External) > 512 || link.Scheme != "https" || link.Hostname() == "" || link.User != nil || !strings.HasPrefix(menus[i].Path, "/pages/") || r.Retain || r.Params != "" {
				return bad("external")
			}
		}
		if r.Params != "" {
			params, err := url.ParseQuery(r.Params)
			if err != nil || len(r.Params) > 512 || strings.ContainsAny(r.Params, "#?") || len(params) > 8 {
				return bad("params")
			}
			for k, v := range params {
				if !validKey(k) || len(v) != 1 || !textOK(v[0], 128) {
					return bad("params")
				}
			}
		}
		if r.Retain && !slices.Contains([]string{"articles", "tickets", "dictionary", "settings", "jobs", "traces", "designer", "workflow"}, menus[i].Component) && !strings.HasPrefix(menus[i].Component, "generated.") && !strings.HasPrefix(menus[i].Component, "plugin.") {
			return bad("retain")
		}
	}
	ops := c.s.catalog()
	for _, f := range v.Flags {
		if !validKey(f.Key) || seen["flag/"+f.Key] || f.Percent < 0 || f.Percent > 100 || len(f.Users) > 100 || len(f.Roles) > 50 {
			return bad("flag")
		}
		seen["flag/"+f.Key] = true
		if f.Operation != "" {
			if seen["op/"+f.Operation] || !slices.ContainsFunc(ops, func(op Operation) bool { return op.Name == f.Operation && !protected(op) }) {
				return bad("operation")
			}
			seen["op/"+f.Operation] = true
		}
	}
	return nil
}
func writeSite(c *request, tx *sql.Tx, v p.SiteControls) (p.SiteControls, error) {
	old, err := loadSite(c.ctx(), tx)
	if err != nil {
		return v, err
	}
	if old.Revision != v.Revision {
		return v, conflict
	}
	if err = checkControls(c, tx, v); err != nil {
		return v, err
	}
	if v.Flags == nil {
		v.Flags = []p.Rollout{}
	}
	if v.Rules == nil {
		v.Rules = []p.NavigationRule{}
	}
	if v.Words == nil {
		v.Words = []p.Translation{}
	}
	v.Revision++
	raw := encoded(v)
	if old.Revision == 0 {
		_, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_site VALUES(1,?,?)", raw, v.Revision)
	} else {
		err = revisionUpdated(tx.ExecContext(c.ctx(), "UPDATE kit_site SET payload=?,revision=? WHERE id=1 AND revision=?", raw, v.Revision, old.Revision))
	}
	if err == nil {
		err = recordConfig(c, tx, "site", "main", v.Revision, encoded(old), raw)
	}
	return v, err
}
func saveSite(c *request, v p.SiteControls) (p.SiteControls, error) {
	if err := c.confirmedLogin(); err != nil {
		return v, err
	}
	out, err := mutate(c, nil, "site", func(tx *sql.Tx) (p.SiteControls, error) { return writeSite(c, tx, v) })
	if err == nil {
		c.s.controls().checked.Store(-1)
	}
	return out, err
}
func (c *request) inRollout(f p.Rollout) bool {
	if !f.Enabled {
		return false
	}
	if len(f.Users)+len(f.Roles) > 0 && !slices.Contains(f.Users, c.login.UserID) && !slices.Contains(f.Roles, c.actor.Role.Key) {
		return false
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(f.Key + "|" + c.login.UserID))
	return int(h.Sum32()%100) < f.Percent
}
func (c *request) siteAccess(db reader) error {
	v, err := c.s.readControls(c.ctx(), db, false)
	if err != nil {
		return err
	}
	if v == nil {
		return nil
	}
	if !c.login.Owner && !slices.Contains(v.Maintenance.Users, c.login.UserID) {
		if msg := notice(v.Maintenance, c.now()); msg != "" {
			if c.op.Name == "Session" || c.op.Permission == "public" {
				c.session.Maintenance = msg
				return nil
			}
			if c.op.Name != "Logout" {
				return fail(503, "maintenance", msg)
			}
		}
	}
	if !protected(c.op) {
		for _, flag := range v.Flags {
			if flag.Operation == c.op.Name && !c.inRollout(flag) {
				return fail(403, "feature_unavailable", "该功能暂未开放")
			}
		}
	}
	return nil
}

// Feature 在服务端按当前用户、主角色和稳定的百分比分组检查功能。
func (call Call) Feature(key string) bool {
	if call.request == nil || call.request.s.controls() == nil {
		return false
	}
	for _, v := range call.request.s.controls().current.Load().Flags {
		if v.Key == key {
			return call.request.inRollout(v)
		}
	}
	return false
}
func siteFeatures(c *request, _ p.Empty) (p.SiteFeatures, error) {
	v, err := c.s.readControls(c.ctx(), c.s.db, false)
	if err != nil {
		return p.SiteFeatures{}, err
	}
	out := p.SiteFeatures{Words: v.Words, Rules: []p.NavigationRule{}, Enabled: []string{}}
	for _, flag := range v.Flags {
		if c.inRollout(flag) {
			out.Enabled = append(out.Enabled, flag.Key)
		}
	}
	if len(v.Rules) > 0 {
		menus, e := visibleMenus(c.ctx(), c.s.db, c.allowed, c.menuActive)
		if e != nil {
			return out, e
		}
		for _, r := range v.Rules {
			if slices.ContainsFunc(menus, func(m p.Menu) bool { return m.Key == r.Key }) {
				out.Rules = append(out.Rules, r)
			}
		}
	}
	var data string
	err = c.s.db.QueryRowContext(c.ctx(), "SELECT payload FROM kit_preferences WHERE user_id=?", c.login.UserID).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		out.Preferences = p.Preferences{Mode: "light", Currency: "CNY", PageSize: 20, DateFormat: "locale"}
		return out, nil
	}
	if err == nil {
		err = json.Unmarshal([]byte(data), &out.Preferences)
	}
	return out, err
}
func savePreferences(c *request, v p.Preferences) (p.Preferences, error) {
	if v.Revision < 0 || !slices.Contains([]string{"", "zh-CN", "en-US"}, v.Language) || !slices.Contains([]string{"light", "dark", "auto"}, v.Mode) || !slices.Contains([]int{10, 20, 50, 100}, v.PageSize) || !slices.Contains([]string{"locale", "iso"}, v.DateFormat) || !slices.Contains([]string{"CNY", "USD", "EUR", "GBP", "JPY", "HKD"}, v.Currency) || len(v.Timezone) > 80 || strings.Contains(v.Timezone, "..") {
		return v, bad("preferences")
	}
	if err := c.checkPreferences(v); err != nil {
		return v, err
	}
	if _, err := time.LoadLocation(v.Timezone); err != nil {
		return v, bad("timezone")
	}
	return mutate(c, nil, c.login.UserID, func(tx *sql.Tx) (p.Preferences, error) {
		v.Revision++
		var r sql.Result
		var err error
		if v.Revision == 1 {
			r, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_preferences VALUES(?,?,1)", c.login.UserID, encoded(v))
		} else {
			r, err = tx.ExecContext(c.ctx(), "UPDATE kit_preferences SET payload=?,revision=? WHERE user_id=? AND revision=?", encoded(v), v.Revision, c.login.UserID, v.Revision-1)
		}
		return v, revisionUpdated(r, err)
	})
}
