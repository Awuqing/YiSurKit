package identity_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/platform"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func TestLookupReferenceMatchesCurrentSessionWithoutCredentials(t *testing.T) {
	ctx := context.Background()
	db, err := storage.Open(ctx, filepath.Join(t.TempDir(), "identity.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now()
	store := &identity.Store{DB: db, AdminPhone: "19900000000", Secret: []byte(identity.Random(32)), Local: true, Clock: func() time.Time { return now }}
	var login identity.Session
	uid := identity.ID()
	err = storage.Write(ctx, db, func(tx *sql.Tx) error {
		if err := platform.Install(ctx, tx, "local", platform.Definition{}); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO users(id,phone_key,masked_phone,display_name,created_at) VALUES(?,?,'masked','test',?)`, uid, identity.ID(), now.Unix()); err != nil {
			return err
		}
		var err error
		login, err = store.Issue(ctx, tx, identity.Request{ID: identity.ID()}, uid, "test")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if user, err := store.Lookup(ctx, db, login.Token); err != nil || user.CSRF != login.CSRF || user.ID != login.ID {
		t.Fatal("正常登录校验被改变", err)
	}
	want := identity.Session{ID: login.ID, UserID: uid, Role: "user", Expires: login.Expires}
	if got, err := store.LookupReference(ctx, db, uid, login.ID); err != nil || got != want {
		t.Fatal("主体引用不应返回任何令牌、CSRF 或额外字段", err)
	}
	denied := func(user, id string) {
		t.Helper()
		if got, err := store.LookupReference(ctx, db, user, id); !errors.Is(err, identity.ErrExpired) || got != (identity.Session{}) {
			t.Fatal("无效会话被接受", err)
		}
	}
	denied(identity.ID(), login.ID)
	denied(uid, identity.ID())
	denied(uid, login.Token)
	denied("", login.ID)
	if _, err = db.ExecContext(ctx, "UPDATE users SET disabled=1 WHERE id=?", uid); err != nil {
		t.Fatal(err)
	}
	denied(uid, login.ID)
	if _, err = db.ExecContext(ctx, "UPDATE users SET disabled=0,phone_key=? WHERE id=?", store.OwnerKey(), uid); err != nil {
		t.Fatal(err)
	}
	if owner, err := store.LookupReference(ctx, db, uid, login.ID); err != nil || !owner.Owner || owner.Role != "admin" || owner.CSRF != "" || owner.Token != "" {
		t.Fatal("初始管理员规则与登录核验不一致", err)
	}
	now = time.Unix(login.Expires, 0)
	denied(uid, login.ID)
}
