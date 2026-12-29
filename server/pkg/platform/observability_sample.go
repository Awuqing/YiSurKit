package platform

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/monitor"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func (x *observationRuntime) nodes(ctx context.Context) ([]p.MonitorNode, error) {
	now := x.s.now()
	nodes, err := storage.List(ctx, x.s.db, "SELECT payload FROM kit_obs_nodes WHERE last_seen>=? ORDER BY last_seen DESC,node_id LIMIT 256", []any{now - 86400}, observationJSON[p.MonitorNode])
	for i, n := range nodes {
		nodes[i].Online = n.LastSeen > now-45
		nodes[i].Current = n.ID == x.node.ID
		nodes[i].Drift = n.Config != x.node.Config || n.Version != x.node.Version
	}
	return nodes, err
}

func observationJSON[T any](row scanner) (v T, err error) {
	var body string
	if err = row.Scan(&body); err == nil {
		err = json.Unmarshal([]byte(body), &v)
	}
	return
}

func health(name string, ok bool, ms int64) p.MonitorHealth {
	h := p.MonitorHealth{Key: name, LatencyMs: ms, State: "healthy"}
	if !ok {
		h.State = "unhealthy"
	}
	return h
}

// 仅探测默认的本地私有文件存储。远端节点使用 OXS 手动探测或受信的业务健康检查。
func (x *observationRuntime) checkStorage(ctx context.Context, force bool) p.MonitorHealth {
	if x.local == nil {
		return p.MonitorHealth{Key: "storage", State: "unavailable"}
	}
	now := x.s.now()
	if !force && x.lastStorage.Key != "" && now < x.storageAt+300 {
		return x.lastStorage
	}
	start := time.Now()
	key := "health_" + random(16)
	test := []byte("health")
	err := x.local.Put(ctx, key, test)
	ok := false
	if err == nil {
		data, readErr := x.local.Get(ctx, key)
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer stop()
		delErr := x.local.Delete(cleanup, key)
		ok = readErr == nil && delErr == nil && bytes.Equal(test, data)
	}
	x.storageAt = now
	x.lastStorage = health("storage", ok, time.Since(start).Milliseconds())
	return x.lastStorage
}

func runProbe(ctx context.Context, key string, f func(context.Context) error) (check p.MonitorHealth) {
	start := time.Now()
	check = health("dependency."+key, false, 0)
	defer func() {
		if recover() != nil {
			check.State = "unhealthy"
		}
		check.LatencyMs = time.Since(start).Milliseconds()
	}()
	if f(ctx) == nil && ctx.Err() == nil {
		check.State = "healthy"
	}
	return
}

func (x *observationRuntime) snapshot(ctx context.Context, force bool) p.MonitorSnapshot {
	x.collect.Lock()
	defer x.collect.Unlock()
	s := x.s
	now := s.now()
	if v := x.latest.Load(); !force && v != nil && v.At <= now && now-v.At < 10 {
		return *v
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	z := p.MonitorSnapshot{At: now, Node: x.node}
	z.Node.Online, z.Node.Current, z.Node.LastSeen = true, true, now
	v := x.sampler.System(ctx, s.cfg.DataDir)
	v["process_uptime"] = float64(max(0, now-s.started))
	v["dropped_spans_total"] = float64(x.traces.Dropped())
	routes := &x.traffic
	if s.gateway != nil {
		routes = &s.gateway.traffic
		v["dropped_logs_total"] = float64(s.gateway.dropped.Load())
	}
	z.Routes = routes.Top(now, 20)
	traffic := x.traffic.Read("*", now)
	v["qps"], v["requests"], v["errors"], v["rejections"] = traffic.Rate, float64(traffic.Requests), float64(traffic.Failures), float64(traffic.Rejections)
	if traffic.Requests > 0 {
		v["error_percent"] = v["errors"] * 100 / v["requests"]
		v["latency_avg"], v["latency_p95"], v["latency_p99"] = float64(traffic.AverageMs), float64(traffic.P95), float64(traffic.P99)
	}
	if nodes, err := x.nodes(ctx); err == nil {
		v["offline_nodes"], v["config_drift"] = 0, 0
		for _, n := range nodes {
			if !n.Current {
				if !n.Online {
					v["offline_nodes"]++
				} else if n.Drift {
					v["config_drift"]++
				}
			}
		}
	}
	db := monitor.Database(ctx, s.db)
	v.SetBool("db_online", db.Reachable)
	v["db_latency"] = float64(db.LatencyMs)
	v["db_open"], v["db_in_use"], v["db_idle"] = float64(db.Open), float64(db.InUse), float64(db.Open-db.InUse)
	v["db_max"], v["db_wait_total"], v["db_wait_seconds_total"] = float64(db.MaxOpen), float64(db.WaitCount), s.db.Stats().WaitDuration.Seconds()
	if m, ok := storage.QueryStats(s.db); ok {
		v["db_queries_total"], v["db_failed_total"], v["db_slow_total"], v["db_disconnected_total"] = float64(m.Total), float64(m.Failed), float64(m.Slow), float64(m.ConnectionErrors)
		if m.Total > 0 {
			v["db_query_avg"] = m.Elapsed.Seconds() * 1000 / float64(m.Total)
			v["db_query_max"] = m.Longest.Seconds() * 1000
		}
	}
	cache := s.cfg.Cache.Stats(ctx)
	v.SetBool("cache_online", cache.Healthy)
	v["cache_latency"], v["cache_errors_total"] = float64(cache.LatencyMs), float64(cache.Errors)
	if cache.Backend == "redis" {
		v["cache_connections"], v["cache_idle"] = float64(cache.Connections), float64(cache.Idle)
		if cache.Healthy {
			if n, ok := s.cfg.Cache.MemoryUsage(ctx); ok {
				v["cache_memory_bytes"] = float64(n)
			}
		}
	} else if cache.Entries >= 0 {
		v["cache_entries"] = float64(cache.Entries)
	}
	if cache.Hits+cache.Misses > 0 {
		v["cache_hit_percent"] = float64(cache.Hits) * 100 / float64(cache.Hits+cache.Misses)
	}
	if q := s.Jobs(); q != nil {
		if o, err := q.Overview(ctx); err == nil {
			v["jobs_waiting"], v["jobs_running"], v["jobs_failed"], v["jobs_workers"] = float64(o.Waiting), float64(o.Running), float64(o.Failed+o.TimedOut), float64(len(o.Nodes))
			if o.Succeeded+o.Failed+o.TimedOut > 0 {
				v["jobs_success_percent"] = float64(o.SuccessRate) / 100
				v["jobs_duration"] = float64(o.AverageMs)
			}
			var failed int64
			if s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM kit_job_queue WHERE state IN ('failed','timed_out') AND ended_at>=?", now-300).Scan(&failed) == nil {
				v["jobs_failed_recent"] = float64(failed)
			}
			var start sql.NullInt64
			if s.db.QueryRowContext(ctx, "SELECT MIN(ready_at) FROM kit_job_queue WHERE state='queued' AND ready_at<=?", now).Scan(&start) == nil {
				v["jobs_wait_oldest"] = 0
				if start.Valid {
					v["jobs_wait_oldest"] = float64(now - start.Int64)
				}
			}
		}
	}
	if s.events() != nil {
		var pending, dead int64
		if s.db.QueryRowContext(ctx, `SELECT COUNT(CASE WHEN state='pending' THEN 1 END),COUNT(CASE WHEN state='dead' THEN 1 END)
 FROM kit_outbox WHERE topic=? AND state IN ('pending','dead')`, eventTopic).Scan(&pending, &dead) == nil {
			v["events_pending"], v["events_dead"] = float64(pending), float64(dead)
		}
	}
	z.Streams = x.streams.Snapshot()
	v["stream_reconnections_total"], v["stream_failures_total"] = 0, 0
	for _, item := range z.Streams {
		v[item.Kind+"_open"] = float64(item.Open)
		v["stream_reconnections_total"] += float64(item.Reconnected)
		v["stream_failures_total"] += float64(item.Failed + item.TimedOut)
	}
	z.Checks = []p.MonitorHealth{
		health("application", s.started > 0, 0), health("database", db.Reachable, db.LatencyMs), health("cache."+cache.Backend, cache.Healthy, cache.LatencyMs),
		health("configuration", s.cfg.Files != nil && (s.cfg.Local || len(s.cfg.Secret) >= 32 && s.cfg.Senders["sms"] != nil), 0),
		x.checkStorage(ctx, force),
	}
	z.Checks = append(z.Checks, x.dependencies(ctx)...)
	v["unhealthy"] = 0
	for _, ck := range z.Checks {
		if ck.State == "unhealthy" {
			v["unhealthy"]++
		}
	}
	z.Metrics = v.Metrics()
	if ctx.Err() == nil {
		x.series.add(z)
		x.latest.Store(&z)
	}
	return z
}

func persistNode(ctx context.Context, tx *sql.Tx, n p.MonitorNode) error {
	var last int64
	err := tx.QueryRowContext(ctx, "SELECT last_seen FROM kit_obs_nodes WHERE node_id=?", n.ID).Scan(&last)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = tx.ExecContext(ctx, "INSERT INTO kit_obs_nodes(node_id,last_seen,payload) VALUES(?,?,?)", n.ID, n.LastSeen, encoded(n))
	} else if err == nil && last < n.LastSeen {
		_, err = tx.ExecContext(ctx, "UPDATE kit_obs_nodes SET last_seen=?,payload=? WHERE node_id=?", n.LastSeen, encoded(n), n.ID)
	}
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "DELETE FROM kit_obs_nodes WHERE last_seen<?", n.LastSeen-86400)
	return err
}
