// 从 YiSurKit/server 运行 go run ../examples/serviceauth/main.go。
// 回环网关、订单服务和授权服务各自监听独立的 HTTPS 端口，使用一次性身份库和测试证书。
package main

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
	"fmt"
	"io"
	"log"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/access"
	"github.com/Awuqing/YiSurKit/server/pkg/app"
	"github.com/Awuqing/YiSurKit/server/pkg/cluster"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/platform"
	"github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/serviceauth"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const permission = "orders.read"

type lookup struct {
	Subject serviceauth.Subject `json:"subject"`
	Order   string              `json:"order"`
}

// 网关拥有现有登录校验能力。外部请求只指定订单编号，不能提交用户或会话引用。
func gateway(store *identity.Store, orders *cluster.Client) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(405)
			return
		}
		cookie, err := r.Cookie("demo")
		if err != nil {
			w.WriteHeader(401)
			return
		}
		login, err := store.Authenticate(r.Context(), cookie.Value)
		if err != nil {
			w.WriteHeader(401)
			return
		}
		ref, err := serviceauth.FromSession(login)
		if err != nil {
			w.WriteHeader(401)
			return
		}
		data, err := json.Marshal(lookup{Subject: ref, Order: strings.TrimPrefix(r.URL.Path, "/")})
		if err != nil {
			w.WriteHeader(500)
			return
		}
		out, err := http.NewRequestWithContext(r.Context(), http.MethodPost, "/lookup", bytes.NewReader(data))
		if err != nil {
			w.WriteHeader(500)
			return
		}
		out.Header.Set("Content-Type", "application/json")
		res, err := orders.Do(out)
		if err != nil {
			w.WriteHeader(503)
			return
		}
		defer res.Body.Close()
		if res.Header.Get("X-Request-ID") != app.RequestID(r.Context()) {
			w.WriteHeader(502)
			return
		}
		w.WriteHeader(res.StatusCode)
	})
}

// 业务服务仅持有订单归属和决策客户端，不接触登录数据库、Cookie 或角色表。
func orderHandler(checks *serviceauth.Client, owners map[string]string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serviceauth.Caller(r.Context()) != "gateway.test" || r.Method != "POST" || r.URL.Path != "/lookup" {
			w.WriteHeader(403)
			return
		}
		var q lookup
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		d.DisallowUnknownFields()
		if d.Decode(&q) != nil || d.Decode(new(any)) != io.EOF {
			w.WriteHeader(400)
			return
		}
		owner, ok := owners[q.Order]
		if !ok {
			w.WriteHeader(403)
			return
		}
		err := checks.Check(r.Context(), q.Subject, permission, owner)
		switch {
		case errors.Is(err, serviceauth.ErrDenied):
			w.WriteHeader(403)
		case err != nil:
			w.WriteHeader(503)
		default:
			w.WriteHeader(204)
		}
	})
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("", "kit-auth-demo-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	db, err := storage.Open(ctx, filepath.Join(dir, "identity.db"))
	if err != nil {
		return err
	}
	defer db.Close()
	store := &identity.Store{DB: db, Secret: []byte(identity.Random(32)), AdminPhone: "19900000000", Local: true}
	login, other, err := fixture(ctx, store)
	if err != nil {
		return err
	}

	// 只为演示生成临时证书并直接信任相应叶证书。实际服务应分别加载部署系统提供的证书和信任根。
	orderCaller, err := issue("orders.test", x509.ExtKeyUsageClientAuth)
	if err != nil {
		return err
	}
	gatewayCaller, err := issue("gateway.test", x509.ExtKeyUsageClientAuth)
	if err != nil {
		return err
	}
	authority, err := issue("authority.test", x509.ExtKeyUsageServerAuth)
	if err != nil {
		return err
	}
	orderServer, err := issue("orders.test", x509.ExtKeyUsageServerAuth)
	if err != nil {
		return err
	}

	decisionEndpoint, err := authority.endpoint(orderCaller).Decisions(store, &access.Engine{}, map[string][]string{"orders.test": {permission}})
	if err != nil {
		return err
	}
	auth := app.New()
	auth.HTTP(decisionEndpoint)
	if err = auth.Start(ctx); err != nil {
		return err
	}
	defer auth.Close()
	checks, err := serviceauth.NewClient(authority.options(auth, orderCaller))
	if err != nil {
		return err
	}
	defer checks.Close()

	orders := app.New()
	orderEndpoint, err := orderServer.endpoint(gatewayCaller).Endpoint([]string{"gateway.test"},
		orderHandler(checks, map[string]string{"mine": login.UserID, "other": other}))
	if err != nil {
		return err
	}
	orders.HTTP(orderEndpoint)
	if err = orders.Start(ctx); err != nil {
		return err
	}
	defer orders.Close()
	rpc, err := serviceauth.Dial(orderServer.options(orders, gatewayCaller))
	if err != nil {
		return err
	}
	defer rpc.Close()

	public, err := issue("gateway.test", x509.ExtKeyUsageServerAuth)
	if err != nil {
		return err
	}
	front := app.New()
	front.HTTP(app.Endpoint{Name: "front", Address: "127.0.0.1:0", Handler: gateway(store, rpc),
		TLS: &tls.Config{Certificates: []tls.Certificate{public.cert}, MinVersion: tls.VersionTLS13}})
	if err = front.Start(ctx); err != nil {
		return err
	}
	defer front.Close()
	browser := &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: public.roots, ServerName: public.name}}}
	defer browser.CloseIdleConnections()
	visit := func(label, key string, want int) error {
		req, err := http.NewRequestWithContext(ctx, "GET", "https://"+front.Address("front")+"/"+key, nil)
		if err != nil {
			return err
		}
		req.AddCookie(&http.Cookie{Name: "demo", Value: login.Token})
		res, err := browser.Do(req)
		if err != nil {
			return err
		}
		res.Body.Close()
		if res.StatusCode != want {
			return fmt.Errorf("%s HTTP %d，预期 %d", label, res.StatusCode, want)
		}
		fmt.Printf("%s HTTP %d\n", label, want)
		return nil
	}
	if err = visit("本人订单", "mine", 204); err != nil {
		return err
	}
	if err = visit("他人订单", "other", 403); err != nil {
		return err
	}
	if _, err = db.ExecContext(ctx, "UPDATE kit_roles SET permissions='[]',revision=revision+1 WHERE key='user'"); err != nil {
		return err
	}
	if err = visit("撤销角色权限后", "mine", 403); err != nil {
		return err
	}
	if err = store.Revoke(ctx, login.UserID, login.ID, identity.ID()); err != nil {
		return err
	}
	return visit("注销原会话后", "mine", 401)
}

func fixture(ctx context.Context, store *identity.Store) (identity.Session, string, error) {
	var login identity.Session
	uid, other := identity.ID(), identity.ID()
	err := storage.Write(ctx, store.DB, func(tx *sql.Tx) error {
		def := platform.Definition{Permissions: []protocol.Permission{{Key: permission, Name: "读取订单"}}, User: []string{permission}}
		if err := platform.Install(ctx, tx, "local", def); err != nil {
			return err
		}
		for _, id := range []string{uid, other} {
			if _, err := tx.ExecContext(ctx, `INSERT INTO users(id,phone_key,masked_phone,display_name,created_at)
				VALUES(?,?,'masked','demo',?)`, id, identity.ID(), time.Now().Unix()); err != nil {
				return err
			}
		}
		var err error
		login, err = store.Issue(ctx, tx, identity.Request{ID: identity.ID()}, uid, "demo")
		return err
	})
	return login, other, err
}

type endpointCert struct {
	name  string
	cert  tls.Certificate
	roots *x509.CertPool
}

func issue(name string, usage x509.ExtKeyUsage) (endpointCert, error) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return endpointCert{}, err
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, key)
	if err != nil {
		return endpointCert{}, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return endpointCert{}, err
	}
	roots := x509.NewCertPool()
	roots.AddCert(leaf)
	return endpointCert{name: name, cert: tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}, roots: roots}, nil
}

func (s endpointCert) endpoint(caller endpointCert) serviceauth.Server {
	return serviceauth.Server{Name: s.name, Address: "127.0.0.1:0", Certificate: s.cert, ClientCAs: caller.roots}
}
func (s endpointCert) options(server *app.App, caller endpointCert) cluster.Options {
	return cluster.Options{Discovery: cluster.Static("https://" + server.Address(s.name)),
		TLSConfig: &tls.Config{ServerName: s.name, RootCAs: s.roots, Certificates: []tls.Certificate{caller.cert}}}
}
