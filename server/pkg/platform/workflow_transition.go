package platform

import (
	"database/sql"
	"errors"
	"slices"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func findStep(v p.WorkflowDesign, key string) (p.WorkflowStep, error) {
	for _, step := range v.Steps {
		if step.Key == key {
			return step, nil
		}
	}
	return p.WorkflowStep{}, conflict
}
func (c *request) flowRecord(tx *sql.Tx, v *p.WorkflowCase, op, to, note string) error {
	var seq int
	if err := tx.QueryRowContext(c.ctx(), "SELECT coalesce(max(sequence_no),0) FROM kit_flow_history WHERE case_id=?", v.ID).Scan(&seq); err != nil {
		return err
	}
	_, err := tx.ExecContext(c.ctx(), `INSERT INTO kit_flow_history(case_id,sequence_no,actor,action_name,step_key,recipient,comment_text,created_at) VALUES(?,?,?,?,?,?,?,?)`,
		v.ID, seq+1, c.login.UserID, op, v.Step, to, note, c.now())
	return err
}

func (c *request) notifyFlow(tx *sql.Tx, v *p.WorkflowCase, uid, title string) error {
	return c.s.inbox(c.ctx(), tx, uid, "workflow", title, v.Name+" · "+v.Title+"（"+v.ID+"）", "/workflow?id="+v.ID)
}

func (c *request) addFlowTask(tx *sql.Tx, v *p.WorkflowCase, uid string, pos int, state string) error {
	step := v.Step
	if state == "copied" {
		step = ""
	}
	if err := revisionUpdated(tx.ExecContext(c.ctx(), "INSERT INTO kit_flow_tasks(case_id,step_key,user_id,position,state) VALUES(?,?,?,?,?)", v.ID, step, uid, pos, state)); err != nil {
		return err
	}
	switch state {
	case "copied":
		return c.notifyFlow(tx, v, uid, "收到审批抄送")
	case "pending":
		return c.notifyFlow(tx, v, uid, "待审批 · "+v.StepName)
	}
	return nil
}
func (c *request) endFlow(tx *sql.Tx, v *p.WorkflowCase, design p.WorkflowDesign, state string) error {
	if _, err := tx.ExecContext(c.ctx(), "UPDATE kit_flow_tasks SET state=CASE WHEN state='queued' THEN 'skipped' ELSE 'closed' END WHERE case_id=? AND state IN ('pending','queued')", v.ID); err != nil {
		return err
	}
	v.State = state
	if state == "approved" && design.JobMethod != "" {
		q := c.s.Jobs()
		if q == nil {
			return fail(409, "jobs_disabled", "该流程需要任务中心，暂时无法完成审批")
		}
		job, err := q.EnqueueTx(c.ctx(), tx, p.JobSubmit{Spec: p.JobSpec{Method: design.JobMethod, Arguments: design.JobArguments}, IdempotencyKey: "workflow:" + v.ID}, "workflow.approved")
		if err != nil {
			return fail(409, "job_unavailable", "审批关联任务暂时不可用，本次审核没有提交")
		}
		v.JobID = job.ID
	}
	title := map[string]string{"approved": "申请已通过", "rejected": "申请被驳回", "withdrawn": "申请已撤回"}[state]
	if err := c.notifyFlow(tx, v, v.ApplicantID, title); err != nil {
		return err
	}
	event := map[string]string{"approved": "WorkflowApproved", "rejected": "WorkflowRejected", "withdrawn": "WorkflowWithdrawn"}[state]
	return c.emit(tx, event, v.ID)
}

func (c *request) enterStep(tx *sql.Tx, v *p.WorkflowCase, design p.WorkflowDesign, next string) error {
	if next == "" {
		return c.endFlow(tx, v, design, "approved")
	}
	for range len(design.Steps) {
		node, err := findStep(design, next)
		if err != nil {
			return err
		}
		v.Step, v.StepName = node.Key, node.Name
		if node.Mode == "branch" {
			next = node.Next
			if node.Condition == "amount_ge" && v.Amount >= node.Threshold || node.Condition == "category" && v.Category == node.Category {
				next = node.Match
			}
			if err = c.flowRecord(tx, v, "branch", next, ""); err != nil {
				return err
			}
			continue
		}
		approvers, err := c.workflowApprovers(tx, node, *v)
		if err != nil {
			return err
		}
		for pos, uid := range approvers {
			state := "pending"
			if node.Mode == "sequence" && pos > 0 {
				state = "queued"
			}
			if err = c.addFlowTask(tx, v, uid, pos, state); err != nil {
				return err
			}
		}
		return nil
	}
	return conflict
}

func (c *request) finishApproval(tx *sql.Tx, v *p.WorkflowCase, design p.WorkflowDesign, node p.WorkflowStep) error {
	if node.Mode == "any" {
		if _, err := tx.ExecContext(c.ctx(), "UPDATE kit_flow_tasks SET state='closed' WHERE case_id=? AND step_key=? AND state='pending'", v.ID, v.Step); err != nil {
			return err
		}
	} else {
		var user string
		err := tx.QueryRowContext(c.ctx(), "SELECT user_id FROM kit_flow_tasks WHERE case_id=? AND step_key=? AND state IN ('queued','pending') ORDER BY position LIMIT 1", v.ID, v.Step).Scan(&user)
		if err == nil {
			if node.Mode == "sequence" {
				if err = c.validWorkflowUsers(tx, []string{user}); err != nil {
					return err
				}
				if err = identity.Updated(tx.ExecContext(c.ctx(), "UPDATE kit_flow_tasks SET state='pending' WHERE case_id=? AND step_key=? AND user_id=? AND state='queued'", v.ID, v.Step, user)); err != nil {
					return err
				}
				return c.notifyFlow(tx, v, user, "轮到你审批 · "+node.Name)
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	return c.enterStep(tx, v, design, node.Next)
}

func (c *request) checkFlowTask(tx *sql.Tx, v *p.WorkflowCase, node p.WorkflowStep) (int, error) {
	var pos int
	var delegated bool
	err := tx.QueryRowContext(c.ctx(), `SELECT position,EXISTS(SELECT 1 FROM kit_flow_history WHERE case_id=? AND step_key=? AND action_name='transfer' AND recipient=?)
   FROM kit_flow_tasks WHERE case_id=? AND step_key=? AND user_id=? AND state='pending'`,
		v.ID, v.Step, c.login.UserID, v.ID, v.Step, c.login.UserID).Scan(&pos, &delegated)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, denied
	}
	if err != nil {
		return 0, err
	}
	// 转交是独立授权，否则角色成员或部门负责人变更后不得继续行使原职务的审批权。
	if !delegated && node.Assignee != "user" {
		ids, err := c.workflowApprovers(tx, node, *v)
		if err != nil {
			return 0, err
		}
		if !slices.Contains(ids, c.login.UserID) {
			return 0, denied
		}
	}
	return pos, nil
}

func (c *request) remindFlow(tx *sql.Tx, v *p.WorkflowCase) error {
	result, err := tx.ExecContext(c.ctx(), "UPDATE kit_flow_cases SET reminded_at=? WHERE id=? AND reminded_at<=?", c.now(), v.ID, c.now()-60)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return limited
	}
	ids, err := storage.List(c.ctx(), tx, "SELECT user_id FROM kit_flow_tasks WHERE case_id=? AND state='pending'", []any{v.ID},
		func(row scanner) (id string, e error) { e = row.Scan(&id); return })
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err = c.notifyFlow(tx, v, id, "审批催办 · "+v.StepName); err != nil {
			return err
		}
	}
	return nil
}
