package platform

import (
	"database/sql"
	"errors"
	"slices"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const maxWorkflowAmount = 9007199254740991

func (c *request) checkWorkflow(tx *sql.Tx, v p.WorkflowDesign) error {
	if !validKey(v.Key) || !textOK(v.Name, 120) || len(v.Steps) == 0 || len(v.Steps) > 32 || len(v.StarterRoles) > 64 || len(encoded(v)) > 60000 {
		return bad("workflow")
	}
	if v.JobMethod != "" {
		if !c.session.Owner {
			return denied
		}
		if c.s.Jobs() == nil || c.s.Jobs().Validate(p.JobSpec{Method: v.JobMethod, Arguments: v.JobArguments}) != nil {
			return fail(400, "invalid_job", "请选择已注册任务并核对固定参数")
		}
	} else if v.JobArguments != "" {
		return bad("job")
	}
	roles := slices.Clone(v.StarterRoles)
	steps := map[string]p.WorkflowStep{}
	for _, node := range v.Steps {
		if _, ok := steps[node.Key]; ok || !validKey(node.Key) || !textOK(node.Name, 120) {
			return bad("step")
		}
		steps[node.Key] = node
		if node.Mode == "branch" {
			if node.Assignee != "" || len(node.Targets) > 0 || node.Match == "" || node.Next == "" || node.Match == node.Next {
				return bad("branches")
			}
			switch node.Condition {
			case "amount_ge":
				if node.Threshold < 0 || node.Threshold > maxWorkflowAmount || node.Category != "" {
					return bad("amount")
				}
			case "category":
				if !textOK(node.Category, 90) || node.Threshold != 0 {
					return bad("category")
				}
			default:
				return bad("condition")
			}
			continue
		}
		if !slices.Contains([]string{"all", "any", "sequence"}, node.Mode) || node.Condition != "" || node.Category != "" || node.Match != "" || node.Threshold != 0 {
			return bad("step")
		}
		if node.Assignee == "leader" {
			if !c.s.cfg.active["organization"] || len(node.Targets) > 0 {
				return fail(400, "no_organization", "部门负责人审批需要启用组织模块")
			}
			continue
		}
		if len(node.Targets) == 0 || len(node.Targets) > 100 {
			return bad("assignees")
		}
		seen := map[string]bool{}
		for _, id := range node.Targets {
			if !textOK(id, 128) || seen[id] {
				return bad("assignees")
			}
			seen[id] = true
		}
		switch node.Assignee {
		case "user":
			if err := c.validWorkflowUsers(tx, node.Targets); err != nil {
				return err
			}
		case "role":
			roles = append(roles, node.Targets...)
		default:
			return bad("assignees")
		}
	}
	slices.Sort(roles)
	roles = slices.Compact(roles)
	for _, r := range roles {
		var ok bool
		if err := tx.QueryRowContext(c.ctx(), `SELECT EXISTS(SELECT 1 FROM kit_roles WHERE "key"=?)`, r).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return bad("role")
		}
	}
	// 所有分支必须可达，不能循环或跳过全部审批。空后继仅用于审批完成。
	state := map[string]int{}
	var walk func(string) bool
	walk = func(key string) bool {
		if key == "" || state[key] == 2 {
			return true
		}
		node, ok := steps[key]
		if !ok || state[key] == 1 {
			return false
		}
		state[key] = 1
		if !walk(node.Next) || !walk(node.Match) {
			return false
		}
		state[key] = 2
		return true
	}
	if !walk(v.Steps[0].Key) || len(state) != len(steps) {
		return fail(400, "invalid_flow", "请检查节点连接，流程不能循环、断开或包含无法到达的节点")
	}
	return nil
}

func (c *request) validWorkflowUsers(tx *sql.Tx, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	var count int
	if err := tx.QueryRowContext(c.ctx(), "SELECT COUNT(*) FROM users WHERE disabled=0 AND id IN (?"+strings.Repeat(",?", len(ids)-1)+")", args...).Scan(&count); err != nil {
		return err
	}
	if count != len(ids) {
		return fail(400, "invalid_participant", "请检查用户编号、账号状态和重复人员")
	}
	return nil
}
func saveWorkflowDesign(c *request, in p.WorkflowDesign) (p.WorkflowDesign, error) {
	return mutate(c, nil, in.Key, func(tx *sql.Tx) (p.WorkflowDesign, error) {
		if err := c.checkWorkflow(tx, in); err != nil {
			return p.WorkflowDesign{}, err
		}
		var latest, live int
		var revision int64
		var enabled bool
		err := tx.QueryRowContext(c.ctx(), `SELECT w.revision,w.live_version,w.enabled,
      (SELECT max(version_no) FROM kit_flow_versions v WHERE v.flow_key=w.flow_key) FROM kit_workflows w WHERE w.flow_key=?`, in.Key).Scan(&revision, &live, &enabled, &latest)
		create := errors.Is(err, sql.ErrNoRows)
		if !create && err != nil {
			return p.WorkflowDesign{}, err
		}
		if in.Revision != revision {
			return p.WorkflowDesign{}, conflict
		}
		if !c.session.Owner && live != 0 {
			old, err := readFlow(c.ctx(), tx, in.Key, live)
			if err != nil {
				return p.WorkflowDesign{}, err
			}
			if old.JobMethod != "" {
				return p.WorkflowDesign{}, denied
			}
		}
		in.Version, in.Revision, in.Enabled, in.CreatedAt = latest+1, revision+1, in.Published, c.now()
		if in.Published {
			live, enabled = in.Version, true
		}
		if create {
			_, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_workflows(flow_key,revision,live_version,enabled) VALUES(?,?,?,?)", in.Key, in.Revision, live, enabled)
		} else {
			err = identity.Updated(tx.ExecContext(c.ctx(), "UPDATE kit_workflows SET revision=?,live_version=?,enabled=? WHERE flow_key=? AND revision=?", in.Revision, live, enabled, in.Key, revision))
		}
		if err != nil {
			return p.WorkflowDesign{}, err
		}
		_, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_flow_versions(flow_key,version_no,payload,created_at) VALUES(?,?,?,?)", in.Key, in.Version, encoded(in), in.CreatedAt)
		return in, err
	})
}

func (c *request) workflowApprovers(tx *sql.Tx, node p.WorkflowStep, v p.WorkflowCase) ([]string, error) {
	var ids []string
	switch node.Assignee {
	case "user":
		if slices.Contains(node.Targets, v.ApplicantID) {
			return nil, fail(409, "self_approval", "申请人不得审批自己的申请")
		}
		if err := c.validWorkflowUsers(tx, node.Targets); err != nil {
			return nil, err
		}
		ids = node.Targets
	case "leader":
		if !c.s.cfg.active["organization"] {
			return nil, fail(409, "no_leader", "请启用组织模块并配置部门负责人")
		}
		var id string
		err := tx.QueryRowContext(c.ctx(), `SELECT t.leader_id FROM kit_accounts a JOIN kit_units u ON u."key"=a.unit JOIN kit_teams t ON t.unit_key=u."key" JOIN users l ON l.id=t.leader_id
    WHERE a.id=? AND u.enabled=1 AND t.enabled=1 AND t.kind='lead' AND l.disabled=0 AND l.id<>a.id`, v.ApplicantID).Scan(&id)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if err == nil {
			ids = []string{id}
		}
	case "role":
		args := []any{v.ApplicantID, c.s.auth.OwnerKey()}
		for _, key := range node.Targets {
			args = append(args, key)
		}
		q := `SELECT id FROM kit_accounts WHERE disabled=0 AND id<>? AND CASE WHEN phone_key=? THEN 'admin' ELSE "role" END IN (?` + strings.Repeat(",?", len(node.Targets)-1) + ") ORDER BY id LIMIT 101"
		var err error
		ids, err = storage.List(c.ctx(), tx, q, args, func(row scanner) (id string, err error) { err = row.Scan(&id); return })
		if err != nil {
			return nil, err
		}
	}
	if len(ids) == 0 || len(ids) > 100 {
		return nil, fail(409, "approver_unavailable", "当前节点没有可用审批人或超过 100 人，请检查角色与负责人配置")
	}
	return ids, nil
}
