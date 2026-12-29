package platform

import (
	"database/sql"
	"errors"
	"strings"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const workflowSelect = `SELECT w.id,w.flow_key,w.version_no,w.flow_name,w.applicant_id,coalesce(u.display_name,''),w.title,w.category,w.amount,w.notes,
 w.step_key,w.step_name,w.state,w.job_id,w.revision,w.created_at,w.updated_at FROM kit_flow_cases w LEFT JOIN users u ON u.id=w.applicant_id WHERE `

func (c *request) workflowName(name string) string {
	user := p.User{Name: name}
	c.actor.ProtectUser(&user, false)
	return user.Name
}
func (c *request) scanWorkflow(row scanner) (v p.WorkflowCase, err error) {
	err = row.Scan(&v.ID, &v.Key, &v.Version, &v.Name, &v.ApplicantID, &v.Applicant, &v.Title, &v.Category, &v.Amount, &v.Notes, &v.Step, &v.StepName, &v.State, &v.JobID, &v.Revision, &v.CreatedAt, &v.UpdatedAt)
	v.Applicant = c.workflowName(v.Applicant)
	return
}
func workflowInbox(c *request, in p.WorkflowInboxQuery) (out p.WorkflowCases, err error) {
	q := workflowSelect
	args := []any{c.login.UserID}
	switch in.Box {
	case "", "todo":
		q += "EXISTS(SELECT 1 FROM kit_flow_tasks t WHERE t.case_id=w.id AND t.user_id=? AND t.state='pending')"
	case "done":
		q += "EXISTS(SELECT 1 FROM kit_flow_tasks t WHERE t.case_id=w.id AND t.user_id=? AND t.state IN ('approved','rejected','transferred'))"
	case "started":
		q += "w.applicant_id=?"
	case "cc":
		q += "EXISTS(SELECT 1 FROM kit_flow_tasks t WHERE t.case_id=w.id AND t.user_id=? AND t.state='copied')"
	case "all":
		if !c.allowed("workflow.manage") {
			return out, denied
		}
		q += "1=1"
		args = nil
	default:
		return out, bad("box")
	}
	if in.State != "" {
		q += " AND w.state=?"
		args = append(args, in.State)
	}
	if word := strings.TrimSpace(in.Word); word != "" {
		q += " AND (REPLACE(w.title,?,'')<>w.title OR REPLACE(w.flow_name,?,'')<>w.flow_name)"
		args = append(args, word, word)
	}
	out.Items, out.Total, err = page(c, in.Page, q+" ORDER BY w.updated_at DESC,w.id", args, c.scanWorkflow)
	return
}

func (c *request) workflowCase(db reader, id string) (p.WorkflowCase, error) {
	q, args := workflowSelect+"w.id=?", []any{id}
	if !c.allowed("workflow.manage") {
		q += " AND (w.applicant_id=? OR EXISTS(SELECT 1 FROM kit_flow_tasks p WHERE p.case_id=w.id AND p.user_id=? AND p.state NOT IN ('queued','skipped')))"
		args = append(args, c.login.UserID, c.login.UserID)
	}
	v, err := c.scanWorkflow(db.QueryRowContext(c.ctx(), q, args...))
	if errors.Is(err, sql.ErrNoRows) {
		err = missing
	}
	return v, err
}

func workflowDetail(c *request, _ p.Empty) (out p.WorkflowDetail, err error) {
	id := c.path("id")
	out.Case, err = c.workflowCase(c.s.db, id)
	if err != nil {
		return
	}
	design, e := readFlow(c.ctx(), c.s.db, out.Case.Key, out.Case.Version)
	if e != nil {
		return out, e
	}
	out.Steps = design.Steps
	// 参与者只能看到实际参与本次申请的人员，不返回其他分支的人员与内部任务参数。
	if !c.allowed("workflow.manage") {
		for i := range out.Steps {
			out.Steps[i].Targets = nil
		}
	}
	out.Participants, err = storage.List(c.ctx(), c.s.db, `SELECT t.user_id,coalesce(u.display_name,''),t.state,t.step_key
    FROM kit_flow_tasks t LEFT JOIN users u ON u.id=t.user_id WHERE t.case_id=? ORDER BY t.step_key,t.position,t.user_id`, []any{id},
		func(row scanner) (v p.WorkflowPerson, e error) {
			e = row.Scan(&v.ID, &v.Name, &v.State, &v.Step)
			v.Name = c.workflowName(v.Name)
			return
		})
	if err != nil {
		return
	}
	out.History, err = storage.List(c.ctx(), c.s.db, `SELECT h.actor,coalesce(u.display_name,''),h.action_name,h.step_key,h.recipient,h.comment_text,h.created_at
    FROM kit_flow_history h LEFT JOIN users u ON u.id=h.actor WHERE h.case_id=? ORDER BY h.sequence_no`, []any{id},
		func(row scanner) (v p.WorkflowEvent, e error) {
			e = row.Scan(&v.Actor, &v.Name, &v.Action, &v.Step, &v.Recipient, &v.Comment, &v.CreatedAt)
			v.Name = c.workflowName(v.Name)
			return
		})
	out.Actions = []string{}
	if out.Case.State == "pending" {
		if out.Case.ApplicantID == c.login.UserID {
			out.Actions = []string{"withdraw", "cc", "remind"}
		}
		for _, v := range out.Participants {
			if v.ID == c.login.UserID && v.State == "pending" {
				out.Actions = []string{"approve", "reject", "transfer", "cc"}
			}
		}
	}
	return
}
