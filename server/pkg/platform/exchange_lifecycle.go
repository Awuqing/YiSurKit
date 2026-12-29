package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"

	"github.com/Awuqing/YiSurKit/server/pkg/exchange"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func (c *request) recordExchange(tx *sql.Tx, job, action, target string, before, after map[string]string) error {
	if err := exchangeEvent(c.ctx(), tx, job, c.session.User.ID, action, target, before, after, c.now()); err != nil {
		return err
	}
	return identity.Audit(c.ctx(), tx, c.session.User.ID, action, target, c.id, c.now())
}
func exchangeEvent(ctx context.Context, tx *sql.Tx, job, actor, action, target string, before, after map[string]string, now int64) error {
	changed := []string{}
	for k, v := range after {
		if prev, ok := before[k]; !ok || prev != v {
			changed = append(changed, k)
		}
	}
	for k := range before {
		if _, ok := after[k]; !ok {
			changed = append(changed, k)
		}
	}
	slices.Sort(changed)
	mask := func(values map[string]string) string {
		safe := map[string]string{}
		for k, v := range values {
			switch k {
			case "name":
				v = exchange.Convert(v, "mask")
			case "email", "phone", "identifier":
				v = exchange.Convert(v, k)
			}
			safe[k] = v
		}
		return encoded(safe)
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO kit_exchange_events(id,job_id,actor,action_key,target_id,old_value,new_value,field_keys,created_at) VALUES(?,?,?,?,?,?,?,?,?)", identity.ID(), job, actor, action, target, mask(before), mask(after), encoded(changed), now)
	return err
}
func exchangeHistory(c *request, in p.ExchangeHistoryQuery) (out p.ExchangeHistory, err error) {
	q := "SELECT id,job_id,actor,action_key,target_id,old_value,new_value,field_keys,created_at FROM kit_exchange_events WHERE 1=1"
	var args []any
	if in.Job != "" {
		q += " AND job_id=?"
		args = append(args, in.Job)
	}
	if in.Target != "" {
		q += " AND target_id=?"
		args = append(args, in.Target)
	}
	out.Items, out.Total, err = page(c, in.Page, q+" ORDER BY created_at DESC,id DESC", args, func(row scanner) (v p.ExchangeEvent, e error) {
		var fields string
		e = row.Scan(&v.ID, &v.Job, &v.Actor, &v.Action, &v.Target, &v.Before, &v.After, &fields, &v.CreatedAt)
		if e == nil {
			e = json.Unmarshal([]byte(fields), &v.Fields)
		}
		return
	})
	return
}
func (x *exchangeStore) policies(ctx context.Context, db reader) ([]p.ExchangeRetention, error) {
	return storage.List(ctx, db, "SELECT job_kind,resource_key,job_state,archive_days,trash_days,purge_days,revision FROM kit_exchange_retention ORDER BY resource_key,job_kind,job_state", nil, func(row scanner) (v p.ExchangeRetention, e error) {
		e = row.Scan(&v.Kind, &v.Resource, &v.State, &v.ArchiveDays, &v.TrashDays, &v.PurgeDays, &v.Revision)
		return
	})
}
func exchangeRetention(c *request, v p.ExchangeRetention) (p.ExchangeRetention, error) {
	if !validExchangeKind(v.Kind) || len(exchange.Fields(v.Resource)) == 0 || !exchangeFinished(v.State) || v.Revision < 0 ||
		v.ArchiveDays < 0 || v.ArchiveDays > 3650 || v.TrashDays < 0 || v.TrashDays > 3650 || v.PurgeDays < 0 || v.PurgeDays > 3650 ||
		v.ArchiveDays > 0 && v.TrashDays > 0 && v.TrashDays <= v.ArchiveDays {
		return v, bad("retention")
	}
	return mutate(c, nil, v.Kind+"/"+v.Resource+"/"+v.State, func(tx *sql.Tx) (p.ExchangeRetention, error) {
		var err error
		if v.Revision == 0 {
			err = revisionUpdated(tx.ExecContext(c.ctx(), "INSERT INTO kit_exchange_retention(job_kind,resource_key,job_state,archive_days,trash_days,purge_days,revision) VALUES(?,?,?,?,?,?,1)", v.Kind, v.Resource, v.State, v.ArchiveDays, v.TrashDays, v.PurgeDays))
		} else {
			err = revisionUpdated(tx.ExecContext(c.ctx(), "UPDATE kit_exchange_retention SET archive_days=?,trash_days=?,purge_days=?,revision=revision+1 WHERE job_kind=? AND resource_key=? AND job_state=? AND revision=?", v.ArchiveDays, v.TrashDays, v.PurgeDays, v.Kind, v.Resource, v.State, v.Revision))
		}
		v.Revision++
		return v, err
	})
}
func exchangeAction(c *request, in p.ExchangeAction) (p.Empty, error) {
	id := c.path("id")
	return mutate(c, nil, id, func(tx *sql.Tx) (p.Empty, error) {
		job, e := scanExchange(tx.QueryRowContext(c.ctx(), exchangeSelect+"id=? AND actor=?", id, c.session.User.ID))
		if e != nil {
			return p.Empty{}, e
		}
		if in.Revision != job.Revision {
			return p.Empty{}, conflict
		}
		return p.Empty{}, c.s.exchange().transition(c.ctx(), tx, job, in.Action, c.session.User.ID)
	})
}
func (x *exchangeStore) transition(ctx context.Context, tx *sql.Tx, job p.ExchangeJob, action, actor string) error {
	now := x.now()
	from := map[string]string{"view": job.View, "state": job.State}
	to := map[string]string{"view": job.View, "state": job.State}
	var err error
	if action == "cancel" {
		if job.State != "uploading" && job.State != "queued" {
			return conflict
		}
		if err = revisionUpdated(tx.ExecContext(ctx, "UPDATE kit_exchange_jobs SET job_state='cancelled',sealed_spec='',expires_at=0,ended_at=?,changed_at=?,revision=revision+1 WHERE id=? AND revision=? AND job_state=?", now, now, job.ID, job.Revision, job.State)); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM kit_exchange_parts WHERE job_id=?", job.ID)
		to["state"] = "cancelled"
	} else {
		if !exchangeFinished(job.State) {
			return conflict
		}
		var prior string
		if err = tx.QueryRowContext(ctx, "SELECT prior_view FROM kit_exchange_jobs WHERE id=?", job.ID).Scan(&prior); err != nil {
			return err
		}
		switch action {
		case "archive":
			if job.View != "active" {
				return conflict
			}
			to["view"] = "archive"
		case "trash":
			if job.View == "trash" {
				return conflict
			}
			prior = job.View
			to["view"] = "trash"
		case "restore":
			switch job.View {
			case "archive":
				to["view"] = "active"
			case "trash":
				to["view"] = prior
			default:
				return conflict
			}
		case "purge":
			if job.View != "trash" {
				return conflict
			}
			err = revisionUpdated(tx.ExecContext(ctx, "DELETE FROM kit_exchange_jobs WHERE id=? AND revision=?", job.ID, job.Revision))
			to = nil
		default:
			return bad("action")
		}
		if to != nil {
			err = revisionUpdated(tx.ExecContext(ctx, "UPDATE kit_exchange_jobs SET view_key=?,prior_view=?,changed_at=?,revision=revision+1 WHERE id=? AND revision=?", to["view"], prior, now, job.ID, job.Revision))
		}
	}
	if err != nil {
		return err
	}
	if err = exchangeEvent(ctx, tx, job.ID, actor, action, job.ID, from, to, now); err != nil {
		return err
	}
	if actor == "system" {
		return identity.Audit(ctx, tx, actor, "ExchangeRetention", job.ID, job.ID, now)
	}
	return nil
}

// 源文件和结果文件始终有明确有效期。只有管理员配置对应规则后才移动或移除任务记录。
func (x *exchangeStore) cleanupExchange(ctx context.Context) error {
	now := x.now()
	return storage.Write(ctx, x.db, func(tx *sql.Tx) error {
		if e := x.lockSystem(ctx, tx); e != nil {
			return e
		}
		jobs, e := storage.List(ctx, tx, exchangeSelect+`((job_state='running' AND started_at<?) OR (job_state<>'running' AND expires_at>0 AND expires_at<=?)) LIMIT 100`, []any{now - 600, now}, scanExchange)
		if e != nil {
			return e
		}
		for _, job := range jobs {
			if job.State == "uploading" || job.State == "queued" {
				if e = x.transition(ctx, tx, job, "cancel", "system"); e != nil {
					return e
				}
				continue
			}
			if job.State == "running" {
				_, e = tx.ExecContext(ctx, "UPDATE kit_exchange_jobs SET job_state='failed',ended_at=?,changed_at=?,failure='执行中断，请核对已处理行数' WHERE id=?", now, now, job.ID)
				if e != nil {
					return e
				}
			}
			if _, e = tx.ExecContext(ctx, "UPDATE kit_exchange_jobs SET expires_at=0,sealed_spec='',result_size=0,result_digest='',revision=revision+1 WHERE id=?", job.ID); e != nil {
				return e
			}
			if _, e = tx.ExecContext(ctx, "DELETE FROM kit_exchange_parts WHERE job_id=?", job.ID); e != nil {
				return e
			}
		}
		policies, e := x.policies(ctx, tx)
		if e != nil {
			return e
		}
		for _, rule := range policies {
			for _, step := range []struct {
				action, where string
				days          int
			}{
				{"purge", "view_key='trash' AND changed_at<=?", rule.PurgeDays},
				{"trash", "view_key<>'trash' AND ended_at<=?", rule.TrashDays},
				{"archive", "view_key='active' AND ended_at<=?", rule.ArchiveDays},
			} {
				if step.days == 0 {
					continue
				}
				list, e := storage.List(ctx, tx, exchangeSelect+"job_kind=? AND resource_key=? AND job_state=? AND "+step.where+" ORDER BY ended_at LIMIT 50", []any{rule.Kind, rule.Resource, rule.State, now - int64(step.days)*86400}, scanExchange)
				if e != nil {
					return e
				}
				for _, job := range list {
					if e = x.transition(ctx, tx, job, step.action, "system"); e != nil {
						return e
					}
				}
			}
		}
		return nil
	})
}
