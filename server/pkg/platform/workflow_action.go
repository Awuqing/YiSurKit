package platform

import (
	"database/sql"
	"errors"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func startWorkflow(c *request, in p.WorkflowStart) (p.WorkflowCase, error) {
	if !validKey(in.Key) || in.Version <= 0 || !textOK(in.Title, 160) || !textOK(in.Category, 90) || in.Amount < 0 || in.Amount > maxWorkflowAmount ||
		len(in.Notes) > 8192 || strings.ContainsRune(in.Notes, 0) || len(in.Copies) > 50 || len(in.EventID) < 8 || !textOK(in.EventID, 128) {
		return p.WorkflowCase{}, bad("application")
	}
	if err := c.limit("workflow:start:"+c.login.UserID, 20, 60); err != nil {
		return p.WorkflowCase{}, err
	}
	var result p.WorkflowCase
	err := storage.Write(c.ctx(), c.s.db, func(tx *sql.Tx) error {
		if err := c.s.lockSystem(c.ctx(), tx); err != nil {
			return err
		}
		if err := c.authenticate(tx); err != nil {
			return err
		}
		uid, checksum := c.login.UserID, identity.Digest(encoded(in))
		var id, prev string
		err := tx.QueryRowContext(c.ctx(), "SELECT id,content_hash FROM kit_flow_cases WHERE applicant_id=? AND event_key=?", uid, in.EventID).Scan(&id, &prev)
		if err == nil {
			if prev != checksum {
				return conflict
			}
			result, err = c.workflowCase(tx, id)
			return err
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var active bool
		if err = tx.QueryRowContext(c.ctx(), "SELECT EXISTS(SELECT 1 FROM kit_workflows WHERE flow_key=? AND enabled=1 AND live_version=?)", in.Key, in.Version).Scan(&active); err != nil {
			return err
		}
		if !active {
			return fail(409, "inactive_flow", "流程已更新或停用，请重新选择")
		}
		design, err := readFlow(c.ctx(), tx, in.Key, in.Version)
		if err != nil {
			return err
		}
		if !c.canStartFlow(design) {
			return denied
		}
		if err = c.validWorkflowUsers(tx, in.Copies); err != nil {
			return err
		}
		now := c.now()
		v := p.WorkflowCase{ID: identity.ID(), Key: in.Key, Name: design.Name, Version: in.Version, ApplicantID: uid, Applicant: c.session.User.Name,
			Title: in.Title, Category: in.Category, Amount: in.Amount, Notes: in.Notes, UpdatedAt: now, CreatedAt: now, Revision: 1, State: "pending"}
		if _, err = tx.ExecContext(c.ctx(), `INSERT INTO kit_flow_cases(id,flow_key,version_no,flow_name,applicant_id,event_key,content_hash,title,category,amount,notes,
      step_key,step_name,state,job_id,created_at,updated_at,reminded_at,revision) VALUES(?,?,?,?,?,?,?,?,?,?,?,'','','pending','',?,?,0,1)`,
			v.ID, v.Key, v.Version, v.Name, uid, in.EventID, checksum, v.Title, v.Category, v.Amount, v.Notes, now, now); err != nil {
			return err
		}
		if err = c.flowRecord(tx, &v, "submit", "", ""); err != nil {
			return err
		}
		for _, copyID := range in.Copies {
			if err = c.addFlowTask(tx, &v, copyID, 0, "copied"); err != nil {
				return err
			}
			if err = c.flowRecord(tx, &v, "cc", copyID, ""); err != nil {
				return err
			}
		}
		if err = c.enterStep(tx, &v, design, design.Steps[0].Key); err != nil {
			return err
		}
		if _, err = tx.ExecContext(c.ctx(), "UPDATE kit_flow_cases SET step_key=?,step_name=? WHERE id=?", v.Step, v.StepName, v.ID); err != nil {
			return err
		}
		result = v
		return c.audit(tx, uid, v.ID)
	})
	if err != nil {
		return p.WorkflowCase{}, err
	}
	return result, nil
}

func actWorkflow(c *request, in p.WorkflowAction) (p.WorkflowCase, error) {
	id, uid := c.path("id"), c.login.UserID
	recipient := in.Action == "cc" || in.Action == "transfer"
	if recipient && !textOK(in.UserID, 128) || !recipient && in.UserID != "" || len(in.Comment) > 2048 || strings.ContainsRune(in.Comment, 0) ||
		in.Action == "reject" && strings.TrimSpace(in.Comment) == "" {
		return p.WorkflowCase{}, bad("action")
	}
	if err := c.limit("workflow:act:"+uid, 60, 60); err != nil {
		return p.WorkflowCase{}, err
	}
	result, err := mutate(c, nil, id, func(tx *sql.Tx) (p.WorkflowCase, error) {
		v, err := c.workflowCase(tx, id)
		if err != nil {
			return v, err
		}
		if v.State != "pending" || in.Revision != v.Revision {
			return v, conflict
		}
		design, err := readFlow(c.ctx(), tx, v.Key, v.Version)
		if err != nil {
			return v, err
		}
		node, err := findStep(design, v.Step)
		if err != nil {
			return v, err
		}
		pos := 0
		if v.ApplicantID == uid {
			if in.Action != "cc" && in.Action != "withdraw" && in.Action != "remind" {
				return v, denied
			}
		} else {
			if in.Action == "withdraw" || in.Action == "remind" {
				return v, denied
			}
			pos, err = c.checkFlowTask(tx, &v, node)
			if err != nil {
				return v, err
			}
		}
		if recipient {
			if in.UserID == uid || in.UserID == v.ApplicantID {
				return v, bad("recipient")
			}
			if err = c.validWorkflowUsers(tx, []string{in.UserID}); err != nil {
				return v, err
			}
		}
		if err = c.flowRecord(tx, &v, in.Action, in.UserID, in.Comment); err != nil {
			return v, err
		}
		switch in.Action {
		case "cc":
			err = c.addFlowTask(tx, &v, in.UserID, 0, "copied")
		case "remind":
			err = c.remindFlow(tx, &v)
		case "withdraw":
			err = c.endFlow(tx, &v, design, "withdrawn")
		case "approve", "reject", "transfer":
			state := map[string]string{"approve": "approved", "reject": "rejected", "transfer": "transferred"}[in.Action]
			if err = identity.Updated(tx.ExecContext(c.ctx(), "UPDATE kit_flow_tasks SET state=? WHERE case_id=? AND step_key=? AND user_id=? AND state='pending'", state, id, v.Step, uid)); err != nil {
				return v, err
			}
			switch in.Action {
			case "approve":
				err = c.finishApproval(tx, &v, design, node)
			case "reject":
				err = c.endFlow(tx, &v, design, "rejected")
			case "transfer":
				err = c.addFlowTask(tx, &v, in.UserID, pos, "pending")
			}
		default:
			return v, bad("action")
		}
		if err != nil {
			return v, err
		}
		v.UpdatedAt = c.now()
		err = identity.Updated(tx.ExecContext(c.ctx(), `UPDATE kit_flow_cases SET state=?,step_key=?,step_name=?,job_id=?,updated_at=?,revision=revision+1 WHERE id=? AND revision=?`,
			v.State, v.Step, v.StepName, v.JobID, v.UpdatedAt, id, v.Revision))
		v.Revision++
		return v, err
	})
	if err == nil {
		c.s.Wake()
	}
	return result, err
}
