package platform

import (
	"database/sql"
	"testing"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func TestEmptyPermissionArraysAndDefinitionSync(t *testing.T) {
	f := start(t, func(cfg *Config) {
		cfg.Definition = Definition{
			User:  []string{},
			Roles: []p.Role{{Key: "viewer", Name: "访客", Scope: "self"}},
		}
	})
	d := f.app.cfg.Definition
	if d.User == nil || d.Admin == nil || d.Reserved == nil {
		t.Fatal("空权限清单不应为 null")
	}
	must(f.app.db.Exec(`UPDATE kit_roles SET permissions='null' WHERE key='viewer';
		UPDATE kit_roles SET permissions='["files"]' WHERE key='user';
		INSERT INTO kit_roles VALUES('legacy','旧岗位','self','null',1)`))
	for i := 0; i < 2; i++ {
		if err := storage.Write(ctx, f.app.db, func(tx *sql.Tx) error { return d.sync(ctx, tx) }); err != nil {
			t.Fatal(err)
		}
	}
	count := 0
	for _, role := range must(f.admin.Roles(ctx, p.Page{})).Items {
		if role.Key == "viewer" || role.Key == "user" || role.Key == "legacy" {
			if role.Permissions == nil || len(role.Permissions) != 0 || role.Revision != 2 {
				t.Fatalf("角色 %s 未正确规范化空权限或重复产生了修订号", role.Key)
			}
			count++
		}
	}
	if count != 3 {
		t.Fatal("角色记录丢失")
	}
	_, session := f.login("19900000004")
	if session.Role.Permissions == nil || len(session.Role.Permissions) != 0 {
		t.Fatal("无权限账号登录后应返回空数组")
	}
}

func TestStandaloneIdentityRetention(t *testing.T) {
	f := start(t)
	first := f.clock.Load()
	f.clock.Add(1)
	f.login("19900000002")
	f.clock.Store(first + 86400)
	if count, err := f.app.cleanup(ctx); err != nil || count != 1 {
		t.Fatalf("清理一天前的挑战失败 %d %v", count, err)
	}
	f.clock.Add(8 * 3600)
	if count, err := f.app.cleanup(ctx); err != nil || count != 2 {
		t.Fatalf("清理到期会话及剩余挑战失败 %d %v", count, err)
	}
	var active int
	if err := f.app.db.QueryRow("SELECT count(*) FROM sessions").Scan(&active); err != nil || active != 1 {
		t.Fatalf("留存边界错误 %d %v", active, err)
	}
}
