package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Awuqing/YiSurKit/server/pkg/blob"
	"github.com/Awuqing/YiSurKit/server/pkg/platform"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/sdk"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
	"github.com/gin-gonic/gin"
)

func TestGinGORM(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	dir := t.TempDir()
	files, err := blob.NewLocal(filepath.Join(dir, "files"))
	if err != nil {
		t.Fatal(err)
	}
	opts := storage.Options{Driver: storage.SQLite, DSN: filepath.Join(dir, "kit.db")}
	if d := os.Getenv("YISURKIT_GORM_TEST_DRIVER"); d != "" {
		opts = storage.Options{Driver: storage.Dialect(d), DSN: os.Getenv("YISURKIT_GORM_TEST_DSN")}
	}
	var db *sql.DB
	feature := newFavorites()
	start := feature.Start
	feature.Start = func(ctx context.Context, s platform.Services) error { db = s.DB; return start(ctx, s) }
	kit, err := platform.Open(ctx, platform.Config{DataDir: dir, DatabaseOptions: opts, RequireEmptyDatabase: true, Files: files, Local: true, AdminPhone: admin,
		Modules: []string{"favorites", "gateway"}, Plugins: []platform.Plugin{feature}})
	if err != nil {
		t.Fatal(err)
	}
	defer kit.Close()
	engine, err := router(kit)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(engine)
	defer server.Close()
	login := func(phone string) (*sdk.Client, p.Session) {
		c, err := sdk.New(server.URL)
		if err != nil {
			t.Fatal(err)
		}
		token, err := c.Challenge(ctx, p.ChallengeRequest{Phone: phone})
		if err != nil {
			t.Fatal(err)
		}
		user, err := c.Login(ctx, p.LoginRequest{Phone: phone, Code: token.LocalCode, ChallengeID: token.ChallengeID})
		if err != nil {
			t.Fatal(err)
		}
		return c, user
	}
	c, user := login(admin)
	guest, _ := login("19900000002")
	list := func(client *sdk.Client) (Favorites, error) {
		return sdk.Plugin[Favorites](ctx, client, "favorites", "GET", "/items", nil)
	}
	add := func() error {
		_, e := sdk.Plugin[p.Empty](ctx, c, "favorites", "POST", "/items", AddFavorite{Label: "设计规范"})
		return e
	}
	var api *sdk.APIError
	if _, err = list(guest); !errors.As(err, &api) || api.Status != 403 {
		t.Fatal("角色检查未生效", err)
	}
	if err = add(); err != nil {
		t.Fatal(err)
	}
	if err = add(); !errors.As(err, &api) || api.Status != 409 {
		t.Fatal("未识别重复记录", err)
	}
	orm, err := openORM(db)
	if err != nil {
		t.Fatal(err)
	}
	undo := errors.New("rollback")
	err = storage.Write(ctx, db, func(tx *sql.Tx) error {
		if e := inTx(ctx, orm, tx).Create(&Favorite{UserID: user.User.ID, Label: "临时记录"}).Error; e != nil {
			return e
		}
		return undo
	})
	if !errors.Is(err, undo) {
		t.Fatal(err)
	}
	if v, e := list(c); e != nil || !slices.Equal(v.Labels, []string{"设计规范"}) {
		t.Fatal("事务未回滚", v, e)
	}
}
