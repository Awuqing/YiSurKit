package serviceauth

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/access"
	"github.com/Awuqing/YiSurKit/server/pkg/app"
	"github.com/Awuqing/YiSurKit/server/pkg/cluster"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/platform"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func issuer(t *testing.T) tls.Certificate {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test client CA"},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageCertSign, IsCA: true, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Leaf: leaf, PrivateKey: key}
}

func clientCert(t *testing.T, ca tls.Certificate, name string, serial int64) tls.Certificate {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{
		SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, leaf, ca.Leaf, pub, ca.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: cert}
}

type fixture struct {
	store                       *identity.Store
	actor, peer, child, outside string
	login                       identity.Session
}

func prepare(t *testing.T) fixture {
	t.Helper()
	ctx := context.Background()
	db, err := storage.Open(ctx, filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	f := fixture{
		store: &identity.Store{DB: db, AdminPhone: "19900000001", Secret: []byte(identity.Random(32)), Local: true},
		actor: identity.ID(), peer: identity.ID(), child: identity.ID(), outside: identity.ID(),
	}
	err = storage.Write(ctx, db, func(tx *sql.Tx) error {
		if err := platform.Install(ctx, tx, "local", platform.Definition{}); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO kit_units(key,parent,name,position) VALUES
			('north','root','北区',1),('south','root','南区',2),('branch','north','分部',1)`)
		if err != nil {
			return err
		}
		for id, unit := range map[string]string{f.actor: "north", f.peer: "north", f.child: "branch", f.outside: "south"} {
			if _, err = tx.ExecContext(ctx, `INSERT INTO users(id,phone_key,masked_phone,display_name,created_at) VALUES(?,?,'masked','test',0)`, id, identity.ID()); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO kit_profiles(user_id,unit,role_key) VALUES(?,?,CASE WHEN ? THEN 'operator' ELSE 'user' END)`, id, unit, id == f.actor); err != nil {
				return err
			}
		}
		f.login, err = f.store.Issue(ctx, tx, identity.Request{ID: identity.ID()}, f.actor, "test")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestRealMTLSAndLiveScope(t *testing.T) {
	ctx := context.Background()
	f := prepare(t)
	v, err := f.store.Authenticate(ctx, f.login.Token)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := FromSession(v)
	if err != nil {
		t.Fatal(err)
	}
	ca := issuer(t)
	orders, report, unknown := clientCert(t, ca, "orders.test", 2), clientCert(t, ca, "report.test", 3), clientCert(t, ca, "unknown.test", 4)
	clients := x509.NewCertPool()
	clients.AddCert(ca.Leaf)
	pair := httptest.NewTLSServer(http.NotFoundHandler())
	roots := x509.NewCertPool()
	roots.AddCert(pair.Certificate())
	serverCert := pair.TLS.Certificates[0]
	pair.Close()
	grants := map[string][]string{"orders.test": {"files"}, "report.test": {"users.read"}}
	listener := Server{Name: "security", Address: "127.0.0.1:0", Certificate: serverCert, ClientCAs: clients}
	ep, err := listener.Decisions(f.store, &access.Engine{}, grants)
	if err != nil {
		t.Fatal(err)
	}
	// 配置应在启动时复制，不能由外部修改扩权。
	grants["orders.test"][0] = "users.read"
	grants["unknown.test"] = []string{"files"}
	base := ep.Handler
	var once sync.Once
	ep.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() {
			body, err := io.ReadAll(r.Body)
			r.Body.Close()
			r.Body = io.NopCloser(bytes.NewReader(body))
			if err != nil || app.RequestID(r.Context()) != "gateway.1" || r.Header.Get("Cookie") != "" ||
				r.Header.Get("Authorization") != "" || r.Header.Get("X-CSRF-Token") != "" || r.Header.Get("X-Internal") != "" {
				t.Error("跟踪或白名单错误")
			}
			for _, secret := range []string{f.login.Token, f.login.CSRF, f.store.AdminPhone, `"masked"`, `"operator"`, `"role"`, `"permissions"`, `"phone"`, `"token"`, `"csrf"`} {
				if bytes.Contains(body, []byte(secret)) {
					t.Error("内部消息中包含凭据或未验证的身份声明")
				}
			}
		})
		base.ServeHTTP(w, r)
	})
	a := app.New()
	a.HTTP(ep)
	if err = a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	addr := "https://" + a.Address("security")
	client := func(cert tls.Certificate) *Client {
		c, err := NewClient(cluster.Options{Discovery: cluster.Static(addr), TLSConfig: &tls.Config{RootCAs: roots, Certificates: []tls.Certificate{cert}}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
	c := client(orders)
	headers := http.Header{"X-Request-Id": {"gateway.1"}, "Authorization": {f.login.Token}, "Cookie": {"sid=" + f.login.Token}, "X-Csrf-Token": {f.login.CSRF}, "X-Internal": {"caller"}}
	visible, err := c.Filter(cluster.WithHeaders(ctx, headers), ref, "files", []string{f.outside, f.peer, f.actor, f.child, f.peer})
	want := []string{f.actor, f.child, f.peer}
	slices.Sort(want)
	if err != nil || !slices.Equal(visible, want) {
		t.Fatal("部门树或重复用户过滤错误", err)
	}
	check := func(c *Client, r Subject, permission, owner string, want error) {
		t.Helper()
		if err := c.Check(ctx, r, permission, owner); !errors.Is(err, want) {
			t.Fatalf("决策 %v，期望 %v", err, want)
		}
	}
	check(c, ref, "users.read", f.child, ErrDenied)
	check(client(report), ref, "users.read", f.child, nil)
	check(client(report), ref, "files", f.child, ErrDenied)
	check(client(unknown), ref, "files", f.child, ErrUnavailable)
	check(client(clientCert(t, issuer(t), "orders.test", 2)), ref, "files", f.child, ErrUnavailable)
	withoutCert := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}, Timeout: time.Second}
	defer withoutCert.CloseIdleConnections()
	if resp, err := withoutCert.Post(addr+path, "application/json", http.NoBody); err == nil {
		resp.Body.Close()
		t.Fatal("未提供客户端证书仍完成 HTTP 请求")
	}
	check(c, Subject{UserID: f.peer, SessionID: ref.SessionID}, "files", f.child, ErrDenied)
	check(c, ref, "files", f.outside, ErrDenied)
	sqlExec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.store.DB.ExecContext(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	sqlExec("UPDATE kit_units SET enabled=0 WHERE key='branch'")
	check(c, ref, "files", f.child, ErrDenied)
	sqlExec("UPDATE kit_units SET enabled=1 WHERE key='branch'")
	sqlExec("UPDATE kit_roles SET scope='unit' WHERE key='operator'")
	check(c, ref, "files", f.child, ErrDenied)
	check(c, ref, "files", f.peer, nil)
	sqlExec("UPDATE kit_roles SET scope='self' WHERE key='operator'")
	check(c, ref, "files", f.peer, ErrDenied)
	check(c, ref, "files", f.actor, nil)
	sqlExec("UPDATE kit_roles SET scope='all' WHERE key='operator'")
	check(c, ref, "files", f.outside, nil)
	sqlExec("UPDATE kit_roles SET permissions='[]' WHERE key='operator'")
	check(c, ref, "files", f.actor, ErrDenied)
	sqlExec(`UPDATE kit_roles SET permissions='["files"]' WHERE key='operator'`)
	sqlExec("UPDATE users SET disabled=1 WHERE id=?", f.actor)
	check(c, ref, "files", f.actor, ErrDenied)
	sqlExec("UPDATE users SET disabled=0 WHERE id=?", f.actor)
	check(c, ref, "files", f.actor, nil)
	// 占用唯一连接，确保超时从客户端贯穿到数据库等待。
	f.store.DB.SetMaxOpenConns(1)
	hold, err := f.store.DB.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	err = c.Check(short, ref, "files", f.actor)
	cancel()
	hold.Close()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("等待决策未遵守时间预算", err)
	}
	if err = c.Check(short, ref, "files", f.actor); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("已取消上下文仍发请求", err)
	}
	if err = f.store.Revoke(ctx, f.actor, v.ID, identity.ID()); err != nil {
		t.Fatal(err)
	}
	check(c, ref, "files", f.actor, ErrDenied)
}

func TestOnlyExplicitClientsAndStructuredInput(t *testing.T) {
	base := &x509.Certificate{DNSNames: []string{"svc.test"}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	if clientName(base) != "svc.test" {
		t.Fatal("合法服务名失效")
	}
	for _, invalid := range []*x509.Certificate{
		{Subject: pkix.Name{CommonName: "svc.test"}, ExtKeyUsage: base.ExtKeyUsage},
		{DNSNames: []string{"*.test"}, ExtKeyUsage: base.ExtKeyUsage},
		{DNSNames: []string{"svc.test", "other.test"}, ExtKeyUsage: base.ExtKeyUsage},
		{DNSNames: base.DNSNames, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}},
		{DNSNames: base.DNSNames, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}},
		{DNSNames: base.DNSNames, ExtKeyUsage: base.ExtKeyUsage, IsCA: true},
	} {
		if clientName(invalid) != "" {
			t.Fatal("接受了非专用客户端身份")
		}
	}
	for _, conf := range []*tls.Config{nil, {}, {RootCAs: x509.NewCertPool()}, {RootCAs: x509.NewCertPool(), Certificates: []tls.Certificate{{}}}} {
		if _, err := NewClient(cluster.Options{Discovery: cluster.Static("https://svc.test"), TLSConfig: conf}); err == nil {
			t.Fatal("接受了缺少证书的调用方")
		}
	}
	if _, err := FromSession(identity.Session{ID: identity.Random(32), UserID: identity.ID()}); err != ErrInvalid {
		t.Fatal("原始令牌可作为引用")
	}
	ref, _ := FromSession(identity.Session{ID: identity.ID(), UserID: identity.ID()})
	body, _ := json.Marshal(query{Subject: ref, Permission: "files", Owners: []string{identity.ID()}})
	for _, v := range []string{string(body) + "{}", string(body[:len(body)-1]) + `,"role":"admin"}`, strings.Repeat(" ", maxMessage+1) + string(body)} {
		if decode(strings.NewReader(v), new(query)) {
			t.Fatal("未拒绝夹带内容或超长请求")
		}
	}
}
