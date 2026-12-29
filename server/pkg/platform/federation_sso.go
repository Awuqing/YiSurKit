package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/events"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/outbox"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// 跟踪记录独立于原授权的级联删除。无论用户退出、管理员撤销还是授权到期，均可在提交后识别。
const ssoSchema = `
CREATE TABLE kit_fed_watches(
 sid VARCHAR(128) PRIMARY KEY, client_id VARCHAR(128) NOT NULL, endpoint_hash VARCHAR(128) NOT NULL,
 token_hash VARCHAR(128) NOT NULL UNIQUE, profile_hash VARCHAR(128) NOT NULL, next_at BIGINT NOT NULL);
CREATE INDEX kit_fed_watches_due ON kit_fed_watches(next_at,sid);
CREATE TABLE kit_fed_notices(
 id VARCHAR(128) PRIMARY KEY, client_id VARCHAR(128) NOT NULL, endpoint_hash VARCHAR(128) NOT NULL,
 event_name VARCHAR(64) NOT NULL, created_at BIGINT NOT NULL, outcome VARCHAR(16) NOT NULL,
 attempts INTEGER NOT NULL, last_at BIGINT NOT NULL, status_code INTEGER NOT NULL);
CREATE INDEX kit_fed_notices_app ON kit_fed_notices(client_id,created_at);
CREATE INDEX kit_fed_notices_created ON kit_fed_notices(created_at,id);
`
const (
	ssoTopic   = "kit.federation.sso"
	ssoProfile = "SSOProfileChanged"
	ssoLogout  = "SSOLogout"
)

var ssoName = regexp.MustCompile("^[a-z][a-z0-9_]{0,62}$")
var errSSOTarget = errors.New("请核对 SSO 通知的应用、独立签名密钥和 HTTPS 接收地址")

type ssoTarget struct {
	endpointHash string
	target       events.Target
}
type ssoRuntime struct {
	targets map[string]ssoTarget
	queue   *outbox.Queue
	mu      sync.Mutex
	done    chan struct{}
	cancel  context.CancelFunc
	stopped bool
}

// 仅部署者可以配置目标。浏览器提交的 OAuth redirect_uri 不能充当服务端回调地址。
func setupSSO(ctx context.Context, s *Server) (*ssoRuntime, error) {
	names := strings.Fields(strings.ReplaceAll(s.env("SSO_TARGETS"), ",", " "))
	if len(names) == 0 {
		return nil, nil
	}
	if len(names) > 128 {
		return nil, errSSOTarget
	}
	x := &ssoRuntime{targets: map[string]ssoTarget{}}
	used := map[string]bool{}
	for _, name := range names {
		if !ssoName.MatchString(name) {
			return nil, errSSOTarget
		}
		prefix := "SSO_" + strings.ToUpper(name) + "_"
		id := s.env(prefix + "CLIENT_ID")
		sink := events.Target{URL: s.env(prefix + "URL"), Secret: []byte(s.env(prefix + "SECRET"))}
		digest := identity.Digest(string(sink.Secret))
		_, duplicate := x.targets[id]
		if len(id) != 22 || sink.Validate() != nil || len(sink.URL) > 2048 || len(sink.Secret) > 4096 || len(strings.TrimSpace(string(sink.Secret))) < 32 || duplicate || used[digest] {
			return nil, errSSOTarget
		}
		var valid bool
		if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM kit_fed_apps WHERE id=?)
            AND NOT EXISTS(SELECT 1 FROM kit_fed_apps WHERE secret_hash=?)`, id, digest).Scan(&valid); err != nil {
			return nil, err
		}
		if !valid || digest == identity.Digest(string(s.auth.Secret)) {
			return nil, errSSOTarget
		}
		// 密钥可轮换。目标地址变更时，已登记的授权与未投递通知不会自动转发给新地址。
		x.targets[id] = ssoTarget{endpointHash: identity.Digest(id + "\x00" + sink.URL), target: sink}
		used[digest] = true
	}
	q, err := outbox.Open(ctx, s.db, ssoTopic, outbox.Options{Lease: 30 * time.Second, RetryDelay: 10 * time.Second, MaxFailures: 5})
	if err != nil {
		return nil, err
	}
	x.queue = q
	return x, nil
}

func (f *loginServices) hasSSO(id string) bool {
	if f.sso == nil {
		return false
	}
	_, ok := f.sso.targets[id]
	return ok
}

// 授权资料只包含当前授权范围内的字段。通知中只携带授权 ID，不直接传送资料。
type externalGrant struct {
	Client, Session, User, Name, Email, Scope string
	Verified                                  bool
}

func (s *Server) externalGrant(ctx context.Context, db reader, hash string) (externalGrant, error) {
	var v externalGrant
	now := s.now()
	err := db.QueryRowContext(ctx, `SELECT e.client_id,e.session_id,s.user_id,u.name,u.email,e.scope,
        EXISTS(SELECT 1 FROM kit_fed_emails b WHERE b.user_id=u.id AND b.address=u.email)
        FROM kit_fed_external e JOIN sessions s ON s.id=e.session_id JOIN kit_accounts u ON u.id=s.user_id
        JOIN kit_fed_apps a ON a.id=e.client_id JOIN kit_fed_policy p ON p.id=1
        WHERE e.token_hash=? AND a.enabled=1 AND e.expires_at>? AND s.expires_at>?
        AND (u.disabled=0 OR u.phone_key=?) AND (p.idle_minutes=0 OR s.last_seen+p.idle_minutes*60>?)`,
		hash, now, now, s.auth.OwnerKey(), now).Scan(&v.Client, &v.Session, &v.User, &v.Name, &v.Email, &v.Scope, &v.Verified)
	return v, err
}
func (v externalGrant) profile(secret []byte) map[string]any {
	out := map[string]any{"sub": identity.MAC(secret, "oauth-sub:"+v.Client+":"+v.User), "name": v.Name}
	if v.Scope == "profile email" && v.Email != "" {
		out["email"] = v.Email
		out["email_verified"] = v.Verified
	}
	return out
}
func (v externalGrant) digest(secret []byte) string {
	return identity.MAC(secret, "oauth-profile:"+encoded(v.profile(secret)))
}

func (c *request) watchGrant(tx *sql.Tx, client, hash string) (string, error) {
	f := c.s.federation()
	if !f.hasSSO(client) {
		return "", nil
	}
	grant, err := c.s.externalGrant(c.ctx(), tx, hash)
	if err != nil {
		return "", err
	}
	if grant.Client != client {
		return "", denied
	}
	sid := identity.ID()
	_, err = tx.ExecContext(c.ctx(), `INSERT INTO kit_fed_watches(sid,client_id,endpoint_hash,token_hash,profile_hash,next_at)
        VALUES(?,?,?,?,?,?)`, sid, client, f.sso.targets[client].endpointHash, hash, grant.digest(c.s.auth.Secret), c.now()+3)
	return sid, err
}

type ssoWatch struct {
	sid, client, endpoint, hash, profile string
}

// 与站点其他 Worker 共享生命周期。轮询和投递互不阻塞，也不占用任务中心的执行额度。
func consumeSSO(ctx context.Context, s *Server) {
	x := s.federation().sso
	if x == nil {
		return
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.stopped || x.done != nil {
		return
	}
	run, cancel := context.WithCancel(ctx)
	x.cancel, x.done = cancel, make(chan struct{})
	go func() {
		scannerDone := make(chan struct{})
		go func() {
			defer close(scannerDone)
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			for run.Err() == nil {
				if err := s.checkWatches(run); err != nil {
					cancel()
					return
				}
				select {
				case <-run.Done():
					return
				case <-ticker.C:
				}
			}
		}()
		_ = x.queue.Run(run, s.deliverSSO)
		cancel()
		<-scannerDone
		x.mu.Lock()
		defer x.mu.Unlock()
		close(x.done)
		x.done, x.cancel = nil, nil
	}()
}
func (x *ssoRuntime) stop() {
	x.mu.Lock()
	x.stopped = true
	if x.cancel != nil {
		x.cancel()
	}
	done := x.done
	x.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (s *Server) checkWatches(ctx context.Context) error {
	now := s.now()
	var ready bool
	if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM kit_fed_watches WHERE next_at<=?)", now).Scan(&ready); err != nil || !ready {
		return err
	}
	return storage.Write(ctx, s.db, func(tx *sql.Tx) error {
		query := `SELECT sid,client_id,endpoint_hash,token_hash,profile_hash FROM kit_fed_watches
            WHERE next_at<=? ORDER BY next_at,sid LIMIT 64`
		if storage.DialectFor(s.db) != storage.SQLite {
			query += " FOR UPDATE SKIP LOCKED"
		}
		batch, err := storage.List(ctx, tx, query, []any{now}, func(row scanner) (v ssoWatch, e error) {
			e = row.Scan(&v.sid, &v.client, &v.endpoint, &v.hash, &v.profile)
			return
		})
		if err != nil {
			return err
		}
		for _, v := range batch {
			g, err := s.externalGrant(ctx, tx, v.hash)
			switch {
			case errors.Is(err, sql.ErrNoRows):
				if err = s.enqueueSSO(ctx, tx, v, ssoLogout, now); err != nil {
					return err
				}
				_, err = tx.ExecContext(ctx, "DELETE FROM kit_fed_watches WHERE sid=?", v.sid)
			case err != nil:
				return err
			case g.Client != v.client:
				return errSSOTarget
			default:
				profile := g.digest(s.auth.Secret)
				if profile != v.profile {
					if err = s.enqueueSSO(ctx, tx, v, ssoProfile, now); err != nil {
						return err
					}
				}
				_, err = tx.ExecContext(ctx, "UPDATE kit_fed_watches SET next_at=?,profile_hash=? WHERE sid=?", now+3, profile, v.sid)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}
func (s *Server) enqueueSSO(ctx context.Context, tx *sql.Tx, v ssoWatch, name string, now int64) error {
	event := events.Event{ID: identity.ID(), Name: name, Version: 1, ResourceID: v.sid, RequestID: identity.ID(), CreatedAt: now}
	_, err := tx.ExecContext(ctx, `INSERT INTO kit_fed_notices(id,client_id,endpoint_hash,event_name,created_at,outcome,attempts,last_at,status_code)
        VALUES(?,?,?,?,?,'',0,0,0)`, event.ID, v.client, v.endpoint, name, now)
	if err != nil {
		return err
	}
	return s.federation().sso.queue.Enqueue(ctx, tx, event.ID, []byte(encoded(event)))
}

func (s *Server) deliverSSO(ctx context.Context, m outbox.Message) error {
	var event events.Event
	if json.Unmarshal(m.Payload, &event) != nil || event.ID != m.Key || event.Version != 1 || event.Name != ssoLogout && event.Name != ssoProfile {
		return events.ErrInvalid
	}
	var client, endpoint, outcome string
	err := s.db.QueryRowContext(ctx, "SELECT client_id,endpoint_hash,outcome FROM kit_fed_notices WHERE id=? AND event_name=?", m.Key, event.Name).Scan(&client, &endpoint, &outcome)
	if err != nil || outcome != "" {
		return err
	}
	target, ok := s.federation().sso.targets[client]
	status := 0
	if !ok || target.endpointHash != endpoint {
		err = errSSOTarget
	} else {
		// 资料更新遇到退出、授权过期或撤销时，不再通知对方同步已失效的授权。
		if event.Name == ssoProfile {
			var hash string
			err = s.db.QueryRowContext(ctx, "SELECT token_hash FROM kit_fed_watches WHERE sid=? AND client_id=?", event.ResourceID, client).Scan(&hash)
			if err == nil {
				_, err = s.externalGrant(ctx, s.db, hash)
			}
			if errors.Is(err, sql.ErrNoRows) {
				outcome, err = "skipped", nil
			}
			if err != nil {
				return err
			}
		}
		if outcome == "" {
			status, err = target.target.Send(ctx, event)
			if err == nil {
				outcome = "sent"
			}
		}
	}
	if _, saveErr := s.db.ExecContext(ctx, "UPDATE kit_fed_notices SET attempts=attempts+1,last_at=?,status_code=?,outcome=? WHERE id=? AND outcome=''", s.now(), status, outcome, event.ID); saveErr != nil {
		return saveErr
	}
	return err
}

func ssoEventHistory(c *request, in p.SSOEventSearch) (p.SSODeliveries, error) {
	out := p.SSODeliveries{Items: []p.SSODelivery{}}
	if c.s.federation().sso == nil {
		return out, nil
	}
	const state = `COALESCE(NULLIF(n.outcome,''),o.state)`
	q := `SELECT n.id,n.client_id,n.event_name,` + state + ` AS event_state,n.attempts,n.status_code,n.created_at,n.last_at
        FROM kit_fed_notices n JOIN kit_outbox o ON o.topic=? AND o.event_key=n.id WHERE 1=1`
	args := []any{ssoTopic}
	if in.ClientID != "" {
		q += " AND n.client_id=?"
		args = append(args, in.ClientID)
	}
	if in.State != "" {
		q += " AND " + state + "=?"
		args = append(args, in.State)
	}
	var err error
	out.Items, out.Total, err = page(c, in.Page, q+" ORDER BY n.created_at DESC,n.id DESC", args, func(row scanner) (v p.SSODelivery, e error) {
		e = row.Scan(&v.ID, &v.ClientID, &v.Event, &v.State, &v.Attempts, &v.Status, &v.CreatedAt, &v.LastAt)
		return
	})
	return out, err
}
func retrySSOEvent(c *request, _ p.Empty) (p.Empty, error) {
	if err := c.confirmedLogin(); err != nil {
		return p.Empty{}, err
	}
	x := c.s.federation().sso
	if x == nil {
		return p.Empty{}, missing
	}
	id := c.path("id")
	return mutate(c, nil, id, func(tx *sql.Tx) (p.Empty, error) {
		if err := c.confirmedLogin(); err != nil {
			return p.Empty{}, err
		}
		var client, endpoint string
		if err := tx.QueryRowContext(c.ctx(), "SELECT client_id,endpoint_hash FROM kit_fed_notices WHERE id=? AND outcome=''", id).Scan(&client, &endpoint); err != nil {
			return p.Empty{}, err
		}
		if t, ok := x.targets[client]; !ok || t.endpointHash != endpoint {
			return p.Empty{}, conflict
		}
		err := x.queue.Retry(c.ctx(), tx, id)
		if errors.Is(err, outbox.ErrNotPending) {
			err = conflict
		}
		return p.Empty{}, err
	})
}
