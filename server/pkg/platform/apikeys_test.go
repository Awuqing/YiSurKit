package platform

import (
	"errors"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/sdk"
	"slices"
	"strings"
	"testing"
)

func TestCredentialBridge(t *testing.T) {
	opts := systemTestOptions(t, "YISURKIT_KEY_TEST")
	f := start(t, func(cfg *Config) {
		if opts.Driver != "" {
			cfg.Database = ""
			cfg.DatabaseOptions = opts
			cfg.RequireEmptyDatabase = true
		}
	})
	a := f.admin
	svc := must(a.CreateService(ctx, p.NewServiceAccount{Name: "文件同步", Role: "user", Unit: "root"}))
	if len(must(a.ServiceAccounts(ctx)).Items) != 1 {
		t.Fatal("服务账号未创建")
	}
	list := must(a.CredentialScopes(ctx, p.CredentialSubject{UserID: svc.ID}))
	if !slices.ContainsFunc(list.Items, func(v p.CredentialScope) bool { return v.Name == "Files" }) || slices.ContainsFunc(list.Items, func(v p.CredentialScope) bool { return v.Name == "Users" || v.Name == "Login" }) {
		t.Fatal("可选接口不符合权限")
	}
	req := p.NewCredential{Name: "同步文件", UserID: svc.ID, Scopes: []string{"Users"}, AllowedIP: "127.0.0.0/8", PerMinute: 30, PerDay: 4, ExpiresAt: f.clock.Load() + 1200}
	_, err := a.CreateCredential(ctx, req)
	wantCode(t, err, "forbidden")
	req.Scopes = []string{"Files", "Upload"}
	v := must(a.CreateCredential(ctx, req))
	if !v.Credential.CanRotate {
		t.Fatal("服务账号凭据应允许所有者轮换")
	}
	id := v.Credential.ID
	if strings.Contains(encoded(must(a.Credentials(ctx, p.CredentialQuery{}))), v.Secret) {
		t.Fatal("列表暴露原值")
	}
	cl := must(sdk.NewBearer(f.url, v.Secret))
	_, err = cl.Session(ctx)
	wantCode(t, err, "forbidden")
	_, err = cl.Download(ctx, "missing")
	wantCode(t, err, "forbidden")
	file := must(cl.Upload(ctx, p.Upload{Name: "file.txt", Data: []byte("OK")}))
	if file.OwnerID != svc.ID {
		t.Fatal("文件归属不正确")
	}
	next := must(a.RotateCredential(ctx, id, p.RotateCredential{ExpiresAt: req.ExpiresAt, Revision: 1}))
	_, err = cl.Files(ctx, p.FileQuery{})
	wantCode(t, err, "unauthorized")
	cl = must(sdk.NewBearer(f.url, next.Secret))
	const n = 9
	results := make(chan error, n)
	for i := 0; i < n; i++ {
		go func() { _, e := cl.Files(ctx, p.FileQuery{}); results <- e }()
	}
	var accepted int
	for i := 0; i < n; i++ {
		if e := <-results; e != nil {
			var api *sdk.APIError
			if !errors.As(e, &api) || api.Status != 429 {
				t.Fatalf("并发请求 %v", e)
			}
		} else {
			accepted++
		}
	}
	count := must(a.Credentials(ctx, p.CredentialQuery{})).Items[0]
	if accepted != 3 || count.Today != 4 || count.Calls != 4 {
		t.Fatalf("额度计算错误 %d %d %d", accepted, count.Today, count.Calls)
	}
	must(a.RevokeCredential(ctx, id, p.Revision{Revision: next.Credential.Revision}))
	_, err = cl.Files(ctx, p.FileQuery{})
	wantCode(t, err, "unauthorized")
	req.AllowedIP = "192.0.2.0/24"
	restricted := must(sdk.NewBearer(f.url, must(a.CreateCredential(ctx, req)).Secret))
	_, err = restricted.Files(ctx, p.FileQuery{})
	wantCode(t, err, "forbidden")
	req.AllowedIP = ""
	cl = must(sdk.NewBearer(f.url, must(a.CreateCredential(ctx, req)).Secret))
	must(a.ChangeAccess(ctx, svc.ID, p.AccessChange{Revision: svc.Revision, Role: "user", Disabled: true}))
	_, err = cl.Files(ctx, p.FileQuery{})
	wantCode(t, err, "unauthorized")
	user, session := f.login("19900000098")
	must(a.ChangeRole(ctx, "apiuser", p.RoleChange{Name: "开发人员", Scope: "self", Permissions: []string{"credentials.issue", "files"}}))
	grant := must(a.GrantRole(ctx, p.RoleGrant{Subject: "user", SubjectID: session.User.ID, Role: "apiuser", Reason: "临时授权"}))
	_, err = user.CreateCredential(ctx, req)
	wantCode(t, err, "forbidden")
	req.UserID = ""
	personal := must(sdk.NewBearer(f.url, must(user.CreateCredential(ctx, req)).Secret))
	if must(personal.Files(ctx, p.FileQuery{})).Total != 0 {
		t.Fatal("个人凭据超出原有数据范围")
	}
	must(a.WithdrawGrant(ctx, grant.ID))
	_, err = personal.Files(ctx, p.FileQuery{})
	wantCode(t, err, "forbidden")
	req.ExpiresAt = f.clock.Load() + 3
	personal = must(sdk.NewBearer(f.url, must(a.CreateCredential(ctx, req)).Secret))
	f.clock.Add(4)
	_, err = personal.Files(ctx, p.FileQuery{})
	wantCode(t, err, "unauthorized")
}
func TestPersonalRotation(t *testing.T) {
	f := start(t, func(c *Config) {
		c.Modules = []string{"apikeys"}
		c.Definition.User = []string{"credentials.issue", "files"}
	})
	member, session := f.login("19900000016")
	input := p.NewCredential{Name: "归档", Scopes: []string{"Files"}, PerMinute: 10, PerDay: 20, ExpiresAt: f.clock.Load() + 1200}
	v := must(member.CreateCredential(ctx, input))
	if !v.Credential.CanRotate || v.Credential.UserID != session.User.ID {
		t.Fatal("个人凭据归属错误")
	}
	row := must(f.admin.Credentials(ctx, p.CredentialQuery{})).Items[0]
	if row.CanRotate {
		t.Fatal("不能为其他个人账号签发秘密")
	}
	_, err := f.admin.RotateCredential(ctx, row.ID, p.RotateCredential{Revision: row.Revision, ExpiresAt: input.ExpiresAt})
	wantCode(t, err, "forbidden")
	must(f.admin.RevokeCredential(ctx, row.ID, p.Revision{Revision: row.Revision}))
}
