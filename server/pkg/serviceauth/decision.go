package serviceauth

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/access"
	"github.com/Awuqing/YiSurKit/server/pkg/app"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const (
	path       = "/internal/authorize"
	MaxOwners  = 128
	maxMessage = 16 << 10
)

var permissionKey = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9._-]{0,127}$`)

// Subject 仅用于内部请求内的主体关联。不包含登录令牌、CSRF 或权限声明。
type Subject struct {
	UserID    string `json:"userId"`
	SessionID string `json:"sessionId"`
}

func (Subject) String() string     { return "serviceauth.Subject{redacted}" }
func (s Subject) GoString() string { return s.String() }

func validID(id string) bool {
	if len(id) != 22 {
		return false
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(id)
	return err == nil && len(b) == 16
}

func (s Subject) valid() bool { return validID(s.UserID) && validID(s.SessionID) }

// FromSession 仅接收网关刚通过 identity.Store 验证的 Session。不能从外部请求解析主体引用。
func FromSession(login identity.Session) (Subject, error) {
	s := Subject{UserID: login.UserID, SessionID: login.ID}
	if !s.valid() {
		return Subject{}, ErrInvalid
	}
	return s, nil
}

type query struct {
	Subject    Subject  `json:"subject"`
	Permission string   `json:"permission"`
	Owners     []string `json:"owners"`
}
type answer struct {
	Allowed []string `json:"allowedOwners"`
}

// 仅接收本业务服务刚从自身数据取得的归属用户 ID，不信任浏览器提交的归属信息。
func (q query) valid() bool {
	if !q.Subject.valid() || !permissionKey.MatchString(q.Permission) || len(q.Owners) == 0 || len(q.Owners) > MaxOwners {
		return false
	}
	for _, id := range q.Owners {
		if !validID(id) {
			return false
		}
	}
	return true
}

func decode(r io.Reader, value any) bool {
	data, err := io.ReadAll(io.LimitReader(r, maxMessage+1))
	if err != nil || len(data) > maxMessage {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	return d.Decode(value) == nil && d.Decode(new(any)) == io.EOF
}

// Decisions 在持有现有身份库的进程注册专用端口。每个客户端只拥有自己获准查询的权限集合。
func (s Server) Decisions(store *identity.Store, engine *access.Engine, grants map[string][]string) (app.Endpoint, error) {
	if store == nil || store.DB == nil || engine == nil || len(store.Secret) < 32 || !identity.ValidPhone(store.AdminPhone) {
		return app.Endpoint{}, ErrOptions
	}
	acl := make(map[string]map[string]bool, len(grants))
	names := make([]string, 0, len(grants))
	for name, keys := range grants {
		if len(keys) == 0 {
			return app.Endpoint{}, ErrOptions
		}
		names = append(names, name)
		acl[name] = make(map[string]bool, len(keys))
		for _, key := range keys {
			if !permissionKey.MatchString(key) {
				return app.Endpoint{}, ErrOptions
			}
			acl[name][key] = true
		}
	}
	return s.Endpoint(names, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != path || r.URL.RawQuery != "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var q query
		if r.Header.Get("Content-Type") != "application/json" || !decode(r.Body, &q) || !q.valid() {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		ctx := r.Context()
		if !acl[Caller(ctx)][q.Permission] {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		allowed, err := evaluate(ctx, store, engine, q)
		switch {
		case errors.Is(err, identity.ErrExpired), errors.Is(err, identity.ErrForbidden):
			w.WriteHeader(http.StatusForbidden)
		case err != nil || ctx.Err() != nil:
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(answer{Allowed: allowed})
		}
	}))
}

func evaluate(ctx context.Context, store *identity.Store, engine *access.Engine, q query) ([]string, error) {
	var allowed []string
	err := storage.Transaction(ctx, store.DB, &sql.TxOptions{ReadOnly: true}, func(tx *sql.Tx) error {
		v, err := store.LookupReference(ctx, tx, q.Subject.UserID, q.Subject.SessionID)
		if err != nil {
			return err
		}
		actor, err := engine.Load(ctx, tx, v)
		if err != nil {
			return err
		}
		if !actor.Allowed(q.Permission) {
			return identity.ErrForbidden
		}
		// 只拼接 Kit 生成的固定 SQL 和占位符，角色、部门规则及查询结果均留在身份服务。
		scope, args := actor.Scope()
		statement := "SELECT u.id FROM kit_accounts u WHERE (" + scope + ") AND u.id IN (?" + strings.Repeat(",?", len(q.Owners)-1) + ") ORDER BY u.id"
		for _, owner := range q.Owners {
			args = append(args, owner)
		}
		allowed, err = storage.List(ctx, tx, statement, args, func(row storage.Scanner) (string, error) {
			var id string
			err := row.Scan(&id)
			return id, err
		})
		return err
	})
	return allowed, err
}
