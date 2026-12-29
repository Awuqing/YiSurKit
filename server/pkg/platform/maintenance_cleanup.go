package platform

import (
	"crypto/hmac"
	"database/sql"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const cleanupRetention = 30 * 86400
const sweepSQL = `SELECT id,created_at,cutoff,pruned,task_count,restored_at FROM kit_maintenance_sweeps`
const archivedRunFields = `id,task,state,started,ended,processed,error_code`

type cleanupSet struct {
	table, key, condition string
	ids                   []string
}

func (c *request) cleanupTargets(db reader, before int64) (v p.MaintenanceCleanup, sets []cleanupSet, err error) {
	v.Before = before
	sets = []cleanupSet{
		{table: "kit_runs", key: "id", condition: `ended>0 AND state IN ('success','failed','interrupted') AND NOT EXISTS(SELECT 1 FROM kit_tasks t WHERE t.run_id=kit_runs.id) AND ended<=?`},
		{table: "sessions", key: "id", condition: "expires_at<=?"},
		{table: "challenges", key: "id", condition: "expires_at<=?"},
	}
	if c.s.cfg.active["federation"] {
		sets = append(sets, cleanupSet{table: "kit_fed_pending", key: "proof", condition: "expires_at<=?"})
	}
	// 选择条件和标识符均为内置常量。每类一次最多处理 200 个，禁止传入用户自定义表或筛选。
	var selected [][]string
	for i, s := range sets {
		q := "SELECT " + s.key + " FROM " + s.table + " WHERE " + s.condition + " ORDER BY " + s.key + " LIMIT 200"
		ids, e := storage.List(c.ctx(), db, q, []any{before}, func(row scanner) (id string, err error) { err = row.Scan(&id); return })
		if e != nil {
			return v, nil, e
		}
		sets[i].ids = ids
		selected = append(selected, ids)
	}
	v.Runs, v.Sessions, v.Challenges = len(selected[0]), len(selected[1]), len(selected[2])
	if len(selected) > 3 {
		v.Tickets = len(selected[3])
	}
	v.Proof = identity.MAC(c.s.auth.Secret, "maintenance-clean/"+encoded([]any{before, c.login.ID, selected}))
	return
}
func previewMaintenanceCleanup(c *request, _ p.Empty) (p.MaintenanceCleanup, error) {
	v, _, err := c.cleanupTargets(c.s.db, c.now()-cleanupRetention)
	return v, err
}
func runMaintenanceCleanup(c *request, in p.MaintenanceCleanup) (p.MaintenanceSweep, error) {
	id := identity.ID()
	return mutate(c, nil, id, func(tx *sql.Tx) (v p.MaintenanceSweep, err error) {
		if err = c.confirmedLogin(); err != nil {
			return
		}
		if age := c.now() - cleanupRetention - in.Before; age < 0 || age > 300 {
			return v, conflict
		}
		plan, sets, err := c.cleanupTargets(tx, in.Before)
		if err != nil {
			return v, err
		}
		n := plan.Sessions + plan.Challenges + plan.Tickets
		if !hmac.Equal([]byte(plan.Proof), []byte(in.Proof)) || plan.Runs+n == 0 || in != plan {
			return v, conflict
		}
		v = p.MaintenanceSweep{ID: id, CreatedAt: c.now(), Before: in.Before, Pruned: n, Runs: plan.Runs}
		if _, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_maintenance_sweeps(id,created_at,cutoff,pruned,task_count) VALUES(?,?,?,?,?)", id, v.CreatedAt, v.Before, n, v.Runs); err != nil {
			return v, err
		}
		for _, s := range sets {
			if len(s.ids) == 0 {
				continue
			}
			args := []any{v.Before}
			for _, item := range s.ids {
				args = append(args, item)
			}
			where := " WHERE " + s.condition + " AND " + s.key + " IN (?" + strings.Repeat(",?", len(s.ids)-1) + ")"
			if s.table == "kit_runs" {
				q := "INSERT INTO kit_maintenance_runs(batch_id," + archivedRunFields + ") SELECT ?," + archivedRunFields + " FROM kit_runs" + where
				if err = checkCleanupAmount(v.Runs)(tx.ExecContext(c.ctx(), q, append([]any{id}, args...)...)); err != nil {
					return v, err
				}
			}
			if err = checkCleanupAmount(len(s.ids))(tx.ExecContext(c.ctx(), "DELETE FROM "+s.table+where, args...)); err != nil {
				return v, err
			}
		}
		return v, nil
	})
}
func checkCleanupAmount(want int) func(sql.Result, error) error {
	return func(r sql.Result, err error) error {
		if err != nil {
			return err
		}
		n, err := r.RowsAffected()
		if err != nil {
			return err
		}
		if int64(want) != n {
			return conflict
		}
		return nil
	}
}
func readSweep(row scanner) (v p.MaintenanceSweep, err error) {
	err = row.Scan(&v.ID, &v.CreatedAt, &v.Before, &v.Pruned, &v.Runs, &v.RestoredAt)
	return
}
func cleanupHistory(c *request, in p.Page) (v p.MaintenanceSweeps, err error) {
	v.Items, v.Total, err = page(c, in, sweepSQL+" ORDER BY created_at DESC,id", nil, readSweep)
	return
}

// 临时认证记录永久失效，不能恢复。只将历史任务按原有标识放回，不调度执行。
func restoreMaintenanceRuns(c *request, _ p.Empty) (p.MaintenanceSweep, error) {
	id := c.path("id")
	return mutate(c, nil, id, func(tx *sql.Tx) (v p.MaintenanceSweep, err error) {
		if err = c.confirmedLogin(); err != nil {
			return
		}
		v, err = readSweep(tx.QueryRowContext(c.ctx(), sweepSQL+" WHERE id=?"+lockRow(c.s.db), id))
		if err != nil {
			return v, err
		}
		if v.Runs == 0 || v.RestoredAt != 0 {
			return v, conflict
		}
		q := "INSERT INTO kit_runs(" + archivedRunFields + ") SELECT " + archivedRunFields + " FROM kit_maintenance_runs WHERE batch_id=?"
		if err = checkCleanupAmount(v.Runs)(tx.ExecContext(c.ctx(), q, id)); err != nil {
			return v, err
		}
		v.RestoredAt = c.now()
		return v, identity.Updated(tx.ExecContext(c.ctx(), "UPDATE kit_maintenance_sweeps SET restored_at=? WHERE id=? AND restored_at=0", v.RestoredAt, id))
	})
}
