package access_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Awuqing/YiSurKit/server/pkg/access"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/platform"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func TestPrimaryRecipients(t *testing.T) {
	ctx := context.Background()
	db, err := storage.Open(ctx, filepath.Join(t.TempDir(), "recipients.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	err = storage.Write(ctx, db, func(tx *sql.Tx) error {
		if err := platform.Install(ctx, tx, "local", platform.Definition{}); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO kit_roles VALUES
			('checker','审核','all','["requests.review"]',1),
			('reader','查阅','all','["requests.read"]',1);
		INSERT INTO users(id,phone_key,masked_phone,display_name,role,disabled,created_at) VALUES
			('owner','root-key','***','所有者','user',0,0),
			('direct','direct-key','***','审核甲','checker',0,0),
			('profile','profile-key','***','审核乙','user',0,0),
			('read','read-key','***','只读','checker',0,0),
			('disabled','disabled-key','***','已停用','checker',1,0);
		INSERT INTO kit_profiles(user_id,role_key) VALUES ('profile','checker'),('read','reader')`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var engine access.Engine
	check := func(permission, owner string, want ...string) {
		t.Helper()
		got, err := engine.PrimaryRecipients(ctx, db, permission, owner)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("%s 接收人应为 %v，得到 %v，错误 %v", permission, want, got, err)
		}
	}
	// 档案主角色优先于账号原角色，所有者与角色同时命中时只投递一次。
	check("requests.review", "root-key", "direct", "owner", "profile")
	check("requests.review", "direct-key", "direct", "profile")
	check("requests.read", "", "read")
	check("owner", "root-key", "owner")
	check("owner", "disabled-key")
	for _, permission := range []string{"", "session"} {
		if _, err = engine.PrimaryRecipients(ctx, db, permission, "root-key"); !errors.Is(err, identity.ErrForbidden) {
			t.Fatalf("不应向全体会话发送待办，权限 %q，错误 %v", permission, err)
		}
	}
	if _, err = db.ExecContext(ctx, `UPDATE kit_roles SET permissions='[]',revision=revision+1 WHERE "key"='checker'`); err != nil {
		t.Fatal(err)
	}
	check("requests.review", "root-key", "owner")
}
