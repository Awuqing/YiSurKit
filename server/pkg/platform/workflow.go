package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func init() {
	registerModule(moduleSpec{
		Key: "workflow", Title: "工作流与审批", Description: "设计审批流程，分派待办并查看处理记录",
		Menus:       []p.Menu{moduleMenu("workflow", "kit_business", "工作流与审批", "Approvals", "session", 60)},
		Permissions: []p.Permission{{Key: "workflow.manage", Name: "设计和发布流程、查看全站审批", Global: true}},
		Routes: []route{
			endpoint("WorkflowDesigns", "GET", "/workflows", "session", "可发起流程与历史版本", listWorkflowDesigns),
			endpoint("SaveWorkflowDesign", "POST", "/workflows", "workflow.manage", "保存新版本或发布审批流程", saveWorkflowDesign),
			endpoint("DisableWorkflow", "POST", "/workflows/{key}/disable", "workflow.manage", "停止接受新申请", disableWorkflow),
			endpoint("StartWorkflow", "POST", "/workflow/cases", "session", "提交申请", startWorkflow),
			endpoint("WorkflowInbox", "GET", "/workflow/cases", "session", "待办、已办、发起与抄送", workflowInbox),
			endpoint("WorkflowDetail", "GET", "/workflow/cases/{id}", "session", "审批进度与历史", workflowDetail),
			endpoint("ActWorkflow", "POST", "/workflow/cases/{id}", "session", "审批、撤回、转交、抄送与催办", actWorkflow),
		},
		Setup: func(ctx context.Context, s *Server) error { return migrateModule(ctx, s, "workflow", workflowSchema) },
	})
}

const workflowSchema = `
CREATE TABLE kit_workflows(
 flow_key VARCHAR(64) PRIMARY KEY,revision BIGINT NOT NULL,live_version INTEGER NOT NULL,enabled INTEGER NOT NULL
);
CREATE TABLE kit_flow_versions(
 flow_key VARCHAR(64) NOT NULL,version_no INTEGER NOT NULL,payload TEXT NOT NULL,created_at BIGINT NOT NULL,
 PRIMARY KEY(flow_key,version_no),FOREIGN KEY(flow_key) REFERENCES kit_workflows(flow_key)
);
CREATE TABLE kit_flow_cases(
 id VARCHAR(64) PRIMARY KEY,flow_key VARCHAR(64) NOT NULL,version_no INTEGER NOT NULL,flow_name VARCHAR(160) NOT NULL,
 applicant_id VARCHAR(128) NOT NULL,event_key VARCHAR(128) NOT NULL,content_hash VARCHAR(128) NOT NULL,
 title VARCHAR(255) NOT NULL,category VARCHAR(128) NOT NULL,amount BIGINT NOT NULL,notes TEXT NOT NULL,
 step_key VARCHAR(64) NOT NULL,step_name VARCHAR(160) NOT NULL,state VARCHAR(16) NOT NULL,job_id VARCHAR(128) NOT NULL,
 created_at BIGINT NOT NULL,updated_at BIGINT NOT NULL,reminded_at BIGINT NOT NULL,revision BIGINT NOT NULL,
 FOREIGN KEY(flow_key,version_no) REFERENCES kit_flow_versions(flow_key,version_no),UNIQUE(applicant_id,event_key)
);
CREATE INDEX kit_flow_initiated ON kit_flow_cases(applicant_id,updated_at);
CREATE TABLE kit_flow_tasks(
 case_id VARCHAR(64) NOT NULL,step_key VARCHAR(64) NOT NULL,user_id VARCHAR(128) NOT NULL,
 position INTEGER NOT NULL,state VARCHAR(16) NOT NULL,
 PRIMARY KEY(case_id,step_key,user_id),FOREIGN KEY(case_id) REFERENCES kit_flow_cases(id)
);
CREATE INDEX kit_flow_assignee ON kit_flow_tasks(user_id,state,case_id);
CREATE TABLE kit_flow_history(
 case_id VARCHAR(64) NOT NULL,sequence_no INTEGER NOT NULL,actor VARCHAR(128) NOT NULL,
 action_name VARCHAR(32) NOT NULL,step_key VARCHAR(64) NOT NULL,recipient VARCHAR(128) NOT NULL,comment_text TEXT NOT NULL,
 created_at BIGINT NOT NULL,PRIMARY KEY(case_id,sequence_no),FOREIGN KEY(case_id) REFERENCES kit_flow_cases(id)
);
`

func (c *request) canStartFlow(v p.WorkflowDesign) bool {
	return len(v.StarterRoles) == 0 || slices.Contains(v.StarterRoles, c.actor.User.Role)
}
func listWorkflowDesigns(c *request, in p.WorkflowDesignQuery) (out p.WorkflowDesigns, err error) {
	if in.History && !c.allowed("workflow.manage") {
		return out, denied
	}
	q := `SELECT v.payload,w.revision,w.live_version,w.enabled FROM kit_workflows w JOIN kit_flow_versions v ON w.flow_key=v.flow_key WHERE 1=1`
	var args []any
	if in.Key != "" {
		q += " AND w.flow_key=?"
		args = append(args, in.Key)
	}
	if !in.History {
		q += " AND w.live_version=v.version_no AND w.enabled=1"
	}
	q += " ORDER BY v.created_at DESC,v.flow_key,v.version_no DESC"
	rows, e := c.s.db.QueryContext(c.ctx(), q, args...)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	out.Items = []p.WorkflowDesign{}
	for rows.Next() {
		var payload string
		var enabled bool
		var live int
		var rev int64
		if err = rows.Scan(&payload, &rev, &live, &enabled); err != nil {
			return
		}
		var item p.WorkflowDesign
		if err = json.Unmarshal([]byte(payload), &item); err != nil {
			return
		}
		item.Revision, item.Enabled = rev, enabled && live == item.Version
		if !in.History {
			if !c.canStartFlow(item) {
				continue
			}
			item.JobMethod, item.JobArguments, item.StarterRoles, item.Steps = "", "", nil, []p.WorkflowStep{}
		} else if !c.session.Owner {
			item.JobArguments = ""
		}
		if out.Total >= in.Offset && len(out.Items) < in.Limit {
			out.Items = append(out.Items, item)
		}
		out.Total++
	}
	err = rows.Err()
	return
}

func readFlow(ctx context.Context, db reader, key string, version int) (out p.WorkflowDesign, err error) {
	var payload string
	err = db.QueryRowContext(ctx, "SELECT payload FROM kit_flow_versions WHERE flow_key=? AND version_no=?", key, version).Scan(&payload)
	if err == nil {
		err = json.Unmarshal([]byte(payload), &out)
	}
	return
}
func disableWorkflow(c *request, in p.Revision) (p.Empty, error) {
	key := c.path("key")
	return mutate(c, nil, key, func(tx *sql.Tx) (p.Empty, error) {
		return p.Empty{}, revisionUpdated(tx.ExecContext(c.ctx(), "UPDATE kit_workflows SET enabled=0,revision=revision+1 WHERE flow_key=? AND revision=? AND enabled=1", key, in.Revision))
	})
}
