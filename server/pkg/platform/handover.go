package platform

import (
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/Awuqing/YiSurKit/server/pkg/access"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
	"slices"
	"strings"
)

// 预览和执行共用同一份资源枚举逻辑。多取一项标记下一批。
const handoverSize = 100

type handoverItem struct {
	ID       string
	Revision int64
}
type handoverList func(*request, reader, string, string) ([]handoverItem, string, error)
type handoverApply func(*request, *sql.Tx, string, string, []handoverItem) error
type handoverSource struct {
	key, module string
	list        handoverList
	move        handoverApply
}

var handoverSources []handoverSource

func registerHandover(key, module string, list handoverList, move handoverApply) {
	if !validKey(key) || !validKey(module) || list == nil || move == nil || slices.ContainsFunc(handoverSources, func(v handoverSource) bool { return v.key == key }) {
		panic("工作交接类型重复或无效 " + key)
	}
	handoverSources = append(handoverSources, handoverSource{key, module, list, move})
	slices.SortFunc(handoverSources, func(a, b handoverSource) int { return strings.Compare(a.key, b.key) })
}

const handoverSchema = `CREATE TABLE kit_handovers(
    id VARCHAR(64) PRIMARY KEY,actor_id VARCHAR(128) NOT NULL,source_id VARCHAR(128) NOT NULL,target_id VARCHAR(128) NOT NULL,
    group_counts TEXT NOT NULL,resource_ids TEXT NOT NULL,disabled INTEGER NOT NULL,reason VARCHAR(256) NOT NULL,created_at BIGINT NOT NULL
);
CREATE INDEX kit_handover_time ON kit_handovers(created_at,id);`

type workPlan struct {
	p.HandoverPlan
	source p.User
	items  map[string][]handoverItem
}

func listWork(c *request, db reader, source, query string) ([]handoverItem, error) {
	return storage.List(c.ctx(), db, query+" LIMIT 101", []any{source}, func(row scanner) (v handoverItem, err error) {
		err = row.Scan(&v.ID, &v.Revision)
		return
	})
}
func planHandover(c *request, db reader, from, to string) (out workPlan, err error) {
	if from == to || from == "" || to == "" {
		return out, bad("source/target")
	}
	a, err := c.user(db, from)
	if err != nil {
		return out, err
	}
	b, err := c.user(db, to)
	if err != nil {
		return out, err
	}
	if a.Owner || b.Disabled {
		return out, fail(400, "invalid_pair", "请从普通账号移交，接收人必须已启用")
	}
	out.source = a
	out.SourceName, out.TargetName, out.Disabled = a.Name, b.Name, a.Disabled
	out.Groups = []p.HandoverGroup{}
	out.items = map[string][]handoverItem{}
	for _, group := range handoverSources {
		if !c.s.cfg.active[group.module] {
			continue
		}
		items, blocked, e := group.list(c, db, from, to)
		if e != nil {
			return out, e
		}
		if len(items) == 0 {
			continue
		}
		count := min(len(items), handoverSize)
		out.items[group.key] = items[:count]
		out.Groups = append(out.Groups, p.HandoverGroup{Kind: group.key, Count: count, More: len(items) > count, Blocked: blocked})
	}
	out.Stamp = identity.MAC(c.s.auth.Secret, "handover/"+encoded([]any{c.login.UserID, a.ID, a.Revision, b.ID, b.Revision, out.Groups, out.items}))
	return out, nil
}
func previewHandover(c *request, v p.HandoverPair) (p.HandoverPlan, error) {
	plan, err := planHandover(c, c.s.db, v.Source, v.Target)
	return plan.HandoverPlan, err
}
func applyHandover(c *request, in p.HandoverInput) (p.HandoverRecord, error) {
	var empty p.HandoverRecord
	if !textOK(in.Reason, 240) || len(in.Kinds) == 0 || len(in.Kinds) > len(handoverSources) || in.Stamp == "" {
		return empty, bad("reason/kinds")
	}
	if err := c.confirmedLogin(); err != nil {
		return empty, err
	}
	id := identity.ID()
	return mutate(c, nil, id, func(tx *sql.Tx) (p.HandoverRecord, error) {
		if err := c.confirmedLogin(); err != nil {
			return empty, err
		}
		plan, err := planHandover(c, tx, in.Source, in.Target)
		if err != nil {
			return empty, err
		}
		if plan.Stamp != in.Stamp {
			return empty, fail(409, "handover_changed", "待交接的工作已变化，请重新预览")
		}
		chosen := map[string][]handoverItem{}
		result := p.HandoverRecord{ID: id, Actor: c.session.User.Name, Source: in.Source, Target: in.Target, SourceName: plan.SourceName, TargetName: plan.TargetName, Reason: in.Reason, CreatedAt: c.now(), Disabled: in.Disable}
		for _, g := range plan.Groups {
			accept := slices.Contains(in.Kinds, g.Kind)
			if in.Disable && (!accept || g.More || plan.Disabled) {
				return empty, fail(409, "handover_remaining", "请先完成本次列出的所有交接，再停用账号")
			}
			if !accept {
				continue
			}
			if g.Blocked != "" {
				return empty, fail(400, "handover_blocked", g.Blocked)
			}
			chosen[g.Kind] = plan.items[g.Kind]
			result.Groups = append(result.Groups, g)
		}
		if len(chosen) != len(in.Kinds) {
			return empty, bad("kinds")
		}
		for _, group := range handoverSources {
			if items := chosen[group.key]; len(items) > 0 {
				if err = group.move(c, tx, in.Source, in.Target, items); err != nil {
					return empty, err
				}
			}
		}
		if in.Disable {
			if err = access.Change(c.ctx(), tx, c.s.auth, c.login.UserID, in.Source, plan.source.Role, nil, true, plan.source.Revision, c.s.definition().NativeRoles); err != nil {
				return empty, err
			}
		}
		if _, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_handovers VALUES(?,?,?,?,?,?,?,?,?)", id, c.login.UserID, in.Source, in.Target, encoded(result.Groups), encoded(chosen), in.Disable, in.Reason, c.now()); err != nil {
			return empty, err
		}
		if err = c.s.inbox(c.ctx(), tx, in.Target, "organization", "工作交接", plan.SourceName+" 的工作已移交给你，请查看相应的业务页面。", ""); err != nil {
			return empty, err
		}
		return result, nil
	})
}

func handovers(c *request, in p.Page) (out p.HandoverLog, err error) {
	out.Items, out.Total, err = page(c, in, `SELECT h.id,u.display_name AS actor_name,h.source_id,a.display_name AS source_name,h.target_id,b.display_name AS target_name,
        h.group_counts,h.disabled,h.reason,h.created_at FROM kit_handovers h
        JOIN users u ON u.id=h.actor_id JOIN users a ON a.id=h.source_id JOIN users b ON b.id=h.target_id
        ORDER BY h.created_at DESC,h.id`, nil, func(row scanner) (v p.HandoverRecord, e error) {
		var raw string
		e = row.Scan(&v.ID, &v.Actor, &v.Source, &v.SourceName, &v.Target, &v.TargetName, &raw, &v.Disabled, &v.Reason, &v.CreatedAt)
		if e == nil {
			e = json.Unmarshal([]byte(raw), &v.Groups)
		}
		return
	})
	return
}

func assignmentList(permission, query, reason string) handoverList {
	return func(c *request, db reader, from, to string) ([]handoverItem, string, error) {
		items, err := listWork(c, db, from, query)
		if err != nil || len(items) == 0 {
			return items, "", err
		}
		err = c.s.checkAssignee(c.ctx(), db, to, permission)
		var denial *failure
		if errors.As(err, &denial) && denial.code == "assignee_forbidden" {
			return items, reason, nil
		}
		return items, "", err
	}
}
