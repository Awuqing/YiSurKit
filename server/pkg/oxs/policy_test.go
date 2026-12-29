package oxs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Awuqing/YiSurKit/server/pkg/blob"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func TestPolicyAndLocation(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	local, err := blob.NewLocal(filepath.Join(dir, "base"))
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"OXS_NORTH_DRIVER": "minio", "OXS_NORTH_ENDPOINT": "https://example.test", "OXS_NORTH_ACCESS_KEY": "access", "OXS_NORTH_SECRET_KEY": "synthetic", "OXS_NORTH_BUCKET": "private"}
	r := Resolver{Base: local, Dir: dir, Tenant: "demo", Env: func(k string) string { return env[k] }}
	o := Initial()
	o.Nodes = []p.OxsNode{{Alias: "images", Driver: "local"}, {Alias: "north", Driver: "minio", Connection: "north", Bucket: "private"}}
	o.Rules = []p.OxsRule{{Node: "images", Media: "image/*", Tenant: "demo", Module: "docs", MinBytes: 4, MaxBytes: 14}, {Node: "north", Module: "docs"}}
	if err := r.Validate(o); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		tenant, module, media string
		size                  int64
		want                  string
	}{
		{"demo", "docs", "image/png", 4, "images"}, {"other", "docs", "image/png", 5, "north"}, {"demo", "docs", "image/png", 15, "north"}, {"demo", "files", "image/png", 6, Default},
	} {
		if n, e := Select(o, tc.tenant, tc.module, tc.media, tc.size); e != nil || n.Alias != tc.want {
			t.Fatal("路由不符", tc)
		}
	}
	loc, _, err := r.Open(o.Nodes[1])
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(loc)
	if strings.Contains(string(raw), "synthetic") || strings.Contains(string(raw), "example.test") {
		t.Fatal("落盘清单泄露凭据或端点")
	}
	env["OXS_NORTH_ENDPOINT"] = "https://other.example.test"
	if _, err = r.Store(loc); !errors.Is(err, ErrConnection) {
		t.Fatal("端点变更不应将旧文件静默重定向")
	}
	for _, n := range []p.OxsNode{{Alias: "../outside", Driver: "local"}, {Alias: "default", Driver: "local"}, {Alias: "bad", Driver: "minio", Connection: "north", Bucket: "other"}, {Alias: "bad", Driver: "obs", Connection: "north", Bucket: "private"}} {
		if err := r.Validate(p.OxsPolicy{Default: Default, Nodes: []p.OxsNode{n}}); err == nil {
			t.Fatal("接受了无效配置", n.Alias)
		}
	}
	if stage := r.Probe(ctx, o.Nodes[0], "probe_00000000000000"); stage != "ok" {
		t.Fatal(stage)
	}
	if err = os.Symlink(t.TempDir(), filepath.Join(dir, "oxs", "unsafe")); err != nil {
		t.Fatal(err)
	}
	if _, _, err = r.Open(p.OxsNode{Alias: "unsafe", Driver: "local"}); err == nil {
		t.Fatal("存储目录接受了符号链接")
	}
}

func TestMigrationChecksAndRollback(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	local, err := blob.NewLocal(filepath.Join(dir, "base"))
	if err != nil {
		t.Fatal(err)
	}
	r := Resolver{Base: local, Dir: dir}
	key := "old_12345678901234567890"
	data := bytes.Repeat([]byte("x"), PartSize+1)
	if err := local.Put(ctx, key, data); err != nil {
		t.Fatal(err)
	}
	target := p.OxsNode{Alias: "backup", Driver: "local"}
	f := p.File{Size: int64(len(data)), Digest: Digest([]byte("wrong"))}
	next := func() string { return "next_12345678901234567890" }
	if _, err = r.Copy(ctx, Base(key), target, f, next); !errors.Is(err, ErrCorrupt) {
		t.Fatal("损坏的源文件未被拒绝")
	}
	f.Digest = Digest(data)
	moved, err := r.Copy(ctx, Base(key), target, f, next)
	if err != nil {
		t.Fatal(err)
	}
	last, err := r.Part(ctx, moved, f.Size, 1)
	if err != nil || string(last) != "x" {
		t.Fatal("单对象按片读取错误", err)
	}
	if _, err = local.Get(ctx, key); err != nil {
		t.Fatal("校验完成前不得移除源文件", err)
	}
	for _, file := range []string{"../bad", "picture.png", "unsafe.html", "1.exe", "bad.svg"} {
		if _, err := Media(file, []byte("plain text")); err == nil {
			t.Fatal("不安全的文件名或类型", file)
		}
	}
}

func TestDifferentTenantsUseSeparateObjectKeys(t *testing.T) {
	dir := t.TempDir()
	base, err := blob.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	const key = "same_random_key_value"
	for _, tenant := range []string{"east", "east_team", ""} {
		store := Scope(base, tenant)
		if err = store.Put(ctx, key, []byte(tenant+"-content")); err != nil {
			t.Fatal(err)
		}
	}
	if err = Scope(base, "east").Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	for _, tenant := range []string{"east_team", ""} {
		data, e := (Resolver{Base: base, Tenant: tenant}).ReadSmall(ctx, Base(key))
		if e != nil || string(data) != tenant+"-content" {
			t.Fatal("跨租户覆盖或删除", e)
		}
	}
}
