package platform

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/blob"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func init() {
	registerModule(moduleSpec{Key: "tickets", Title: "工单管理", Description: "提交、分派、回复和跟进服务工单",
		Permissions: []p.Permission{{Key: "tickets.manage", Name: "分派和处理所有工单", Global: true}},
		Menus:       []p.Menu{moduleMenu("tickets", "kit_business", "服务工单", "Support", "session", 20)},
		Routes: []route{
			endpoint("Tickets", "GET", "/tickets", "session", "查看我的工单或服务队列", tickets),
			endpoint("TicketDetail", "GET", "/tickets/{id}", "session", "查看工单和处理记录", readTicket),
			endpoint("OpenTicket", "POST", "/tickets", "session", "提交工单", openTicket),
			endpoint("UpdateTicket", "PUT", "/tickets/{id}", "session", "分派、回复和处理工单", updateTicket),
			endpoint("DownloadTicketFile", "GET", "/tickets/{id}/files/{file}", "session", "下载当前工单附件", downloadTicketFile),
		}, Setup: func(ctx context.Context, s *Server) error { return migrateModule(ctx, s, "tickets", ticketSchema) }})
}

const ticketSchema = `CREATE TABLE kit_tickets(
 id VARCHAR(64) PRIMARY KEY,owner VARCHAR(128) NOT NULL,agent VARCHAR(128) NOT NULL,
 subject VARCHAR(180) NOT NULL,category VARCHAR(64) NOT NULL,state VARCHAR(32) NOT NULL,priority INTEGER NOT NULL,
 due BIGINT NOT NULL,created_at BIGINT NOT NULL,updated_at BIGINT NOT NULL,revision BIGINT NOT NULL,
 FOREIGN KEY(owner) REFERENCES users(id)
);
CREATE INDEX kit_tickets_owner ON kit_tickets(owner,updated_at);
CREATE INDEX kit_tickets_agent ON kit_tickets(agent,state,due);
CREATE TABLE kit_ticket_entries(
 ticket_id VARCHAR(64) NOT NULL,revision BIGINT NOT NULL,actor VARCHAR(128) NOT NULL,action VARCHAR(32) NOT NULL,
 body TEXT NOT NULL,file_id VARCHAR(64) NOT NULL,filename VARCHAR(180) NOT NULL,file_digest VARCHAR(128) NOT NULL,created_at BIGINT NOT NULL,
 PRIMARY KEY(ticket_id,revision),FOREIGN KEY(ticket_id) REFERENCES kit_tickets(id) ON DELETE CASCADE
);`

const ticketSelect = `SELECT t.id,t.owner,u.display_name,t.agent,coalesce(a.display_name,''),t.subject,t.category,t.state,
 t.priority,t.due,t.created_at,t.updated_at,t.revision FROM kit_tickets t JOIN users u ON u.id=t.owner
 LEFT JOIN users a ON a.id=t.agent WHERE `

func scanTicket(row scanner) (v p.Ticket, e error) {
	e = row.Scan(&v.ID, &v.Owner, &v.OwnerName, &v.Agent, &v.AgentName, &v.Subject, &v.Category, &v.State, &v.Priority, &v.Due, &v.CreatedAt, &v.UpdatedAt, &v.Revision)
	return
}
func tickets(c *request, in p.TicketQuery) (out p.Tickets, err error) {
	q := ticketSelect
	var args []any
	if !c.allowed("tickets.manage") && in.View != "" && in.View != "mine" {
		return out, denied
	}
	switch in.View {
	case "", "mine":
		q += "t.owner=?"
		args = []any{c.login.UserID}
	case "assigned":
		q += "t.agent=?"
		args = []any{c.login.UserID}
	case "unassigned":
		q += "t.agent='' AND t.state='open'"
	case "overdue":
		q += "t.due>0 AND t.due<=? AND t.state NOT IN ('resolved','closed')"
		args = []any{c.now()}
	case "all":
		q += "1=1"
	default:
		return out, bad("view")
	}
	if in.State != "" {
		q += " AND t.state=?"
		args = append(args, in.State)
	}
	if in.Keyword != "" {
		q += " AND (replace(lower(t.subject),lower(?),'')<>lower(t.subject) OR t.id=?)"
		args = append(args, in.Keyword, in.Keyword)
	}
	out.Items, out.Total, err = page(c, in.Page, q+" ORDER BY t.updated_at DESC,t.id", args, scanTicket)
	return
}
func currentTicket(c *request, db reader, id string) (p.Ticket, error) {
	q, args := ticketSelect+"t.id=?", []any{id}
	if !c.allowed("tickets.manage") {
		q += " AND t.owner=?"
		args = append(args, c.login.UserID)
	}
	return scanTicket(db.QueryRowContext(c.ctx(), q, args...))
}
func readTicket(c *request, _ p.Empty) (out p.TicketDetail, err error) {
	id := c.path("id")
	out.Ticket, err = currentTicket(c, c.s.db, id)
	if err != nil {
		return
	}
	out.History, err = storage.List(c.ctx(), c.s.db, `SELECT e.revision,e.actor,u.display_name,e.action,e.body,e.file_id,e.filename,e.created_at
 FROM kit_ticket_entries e JOIN users u ON u.id=e.actor WHERE ticket_id=? AND e.revision<=? ORDER BY e.revision`, []any{id, out.Ticket.Revision}, func(row scanner) (v p.TicketEntry, e error) {
		e = row.Scan(&v.Revision, &v.Actor, &v.ActorName, &v.Action, &v.Body, &v.FileID, &v.Filename, &v.Time)
		return
	})
	return
}
func addTicketEntry(c *request, tx *sql.Tx, t p.Ticket, action, body, file string) (p.Ticket, error) {
	if body != "" && !validContent(body, 8192) {
		return t, bad("body")
	}
	var f p.File
	if file != "" {
		if !c.allowed("files") {
			return t, denied
		}
		q, args := c.fileView()
		var err error
		f, err = c.scanFile(tx.QueryRowContext(c.ctx(), q+" AND f.id=? AND f.owner=?", append(args, file, c.login.UserID)...))
		if err != nil {
			return t, err
		}
	}
	if _, err := tx.ExecContext(c.ctx(), "INSERT INTO kit_ticket_entries VALUES(?,?,?,?,?,?,?,?,?)", t.ID, t.Revision, c.login.UserID, action, body, f.ID, f.Name, f.Digest, c.now()); err != nil {
		return t, err
	}
	for i, user := range []string{t.Owner, t.Agent} {
		if i == 1 && user == t.Owner {
			continue
		}
		if user != "" && user != c.login.UserID {
			if err := c.s.inbox(c.ctx(), tx, user, "tickets", "工单有新进展", t.Subject, "/tickets"); err != nil {
				return t, err
			}
		}
	}
	return currentTicket(c, tx, t.ID)
}
func openTicket(c *request, in p.OpenTicket) (p.Ticket, error) {
	if !textOK(in.Subject, 160) || !textOK(in.Category, 64) || !validContent(in.Body, 8192) || in.Priority < 0 || in.Priority > 2 {
		return p.Ticket{}, bad("ticket")
	}
	if err := c.limit("tickets:"+c.login.UserID, 30, 3600); err != nil {
		return p.Ticket{}, err
	}
	t := p.Ticket{ID: identity.ID(), Owner: c.login.UserID, Revision: 1}
	return mutate(c, in, t.ID, func(tx *sql.Tx) (p.Ticket, error) {
		if _, err := tx.ExecContext(c.ctx(), "INSERT INTO kit_tickets VALUES(?,?,'',?,?,'open',?,0,?,?,1)", t.ID, t.Owner, in.Subject, in.Category, in.Priority, c.now(), c.now()); err != nil {
			return t, err
		}
		return addTicketEntry(c, tx, t, "open", in.Body, in.FileID)
	})
}
func (s *Server) checkAssignee(ctx context.Context, db reader, user, permission string) error {
	var owner bool
	if err := db.QueryRowContext(ctx, "SELECT phone_key=? FROM users WHERE id=? AND disabled=0", s.auth.OwnerKey(), user).Scan(&owner); err != nil {
		return err
	}
	a, err := s.policy.Load(ctx, db, identity.Session{UserID: user, Owner: owner})
	if err != nil {
		return err
	}
	a, _, err = s.resolveRoles(ctx, db, a)
	if err != nil {
		return err
	}
	if !a.Allowed(permission) {
		return fail(400, "assignee_forbidden", "请选择有处理权限的账号")
	}
	return nil
}
func updateTicket(c *request, in p.TicketAction) (p.Ticket, error) {
	id := c.path("id")
	return mutate(c, in, id, func(tx *sql.Tx) (p.Ticket, error) {
		t, err := currentTicket(c, tx, id)
		if err != nil {
			return t, err
		}
		if t.Revision != in.Revision {
			return t, conflict
		}
		if t.Revision >= 500 && in.Action != "close" && in.Action != "resolve" {
			return t, fail(409, "ticket_full", "工单记录已满，请另开工单")
		}
		staff := c.allowed("tickets.manage")
		if t.State == "closed" && in.Action != "reopen" || t.State == "resolved" && in.Action != "reopen" && in.Action != "close" {
			return t, conflict
		}
		switch in.Action {
		case "assign", "claim":
			if !staff {
				return t, denied
			}
			if in.Action == "claim" {
				if t.Agent != "" {
					return t, conflict
				}
				in.Agent = c.login.UserID
			}
			if in.Due != 0 && in.Due <= c.now() {
				return t, bad("due")
			}
			if err := c.s.checkAssignee(c.ctx(), tx, in.Agent, "tickets.manage"); err != nil {
				return t, err
			}
			t.Agent, t.Due, t.State = in.Agent, in.Due, "processing"
		case "reply", "wait", "resolve":
			if strings.TrimSpace(in.Body) == "" {
				return t, bad("body")
			}
			if in.Action != "reply" && !staff {
				return t, denied
			}
			if staff && (t.Owner != c.login.UserID || in.Action != "reply") && t.Agent == "" {
				t.Agent = c.login.UserID
			}
			t.State = "processing"
			if t.Agent == "" {
				t.State = "open"
			}
			if in.Action == "wait" {
				t.State = "waiting"
			}
			if in.Action == "resolve" {
				t.State = "resolved"
			}
		case "close":
			t.State = "closed"
		case "reopen":
			if t.State != "closed" && t.State != "resolved" {
				return t, conflict
			}
			t.Due = 0
			if t.Agent != "" {
				// 已结单的负责人可能已离岗。重新打开时让其他同事可以认领。
				if e := c.s.checkAssignee(c.ctx(), tx, t.Agent, "tickets.manage"); e != nil {
					var denial *failure
					if !errors.Is(e, sql.ErrNoRows) && (!errors.As(e, &denial) || denial.code != "assignee_forbidden") {
						return t, e
					}
					t.Agent = ""
				}
			}
			t.State = "processing"
			if t.Agent == "" {
				t.State = "open"
			}
		default:
			return t, bad("action")
		}
		if err = identity.Updated(tx.ExecContext(c.ctx(), "UPDATE kit_tickets SET agent=?,due=?,state=?,updated_at=?,revision=revision+1 WHERE id=? AND revision=?", t.Agent, t.Due, t.State, c.now(), id, in.Revision)); err != nil {
			return t, err
		}
		t.Revision++
		return addTicketEntry(c, tx, t, in.Action, in.Body, in.FileID)
	})
}

// 附件只授权给该工单的参与者。文件替换、过期或移入回收站后不再可读。
func ticketFile(c *request, db reader) (p.File, error) {
	id := c.path("id")
	if _, err := currentTicket(c, db, id); err != nil {
		return p.File{}, err
	}
	q := `SELECT f.id,f.owner,f.name,f.size,f.digest,f.created FROM kit_files f
 JOIN kit_ticket_entries e ON e.file_id=f.id AND e.actor=f.owner AND e.file_digest=f.digest
 WHERE e.ticket_id=? AND f.id=? AND f.size<=?`
	args := []any{id, c.path("file"), blob.MaxBytes}
	if c.s.oxs() != nil {
		q += " AND NOT EXISTS(SELECT 1 FROM kit_oxs_media m WHERE m.file_id=f.id AND (m.trashed_at<>0 OR m.parent_id<>'' OR (m.expires_at>0 AND m.expires_at<=?)))"
		args = append(args, c.now())
	}
	return c.scanFile(db.QueryRowContext(c.ctx(), q, args...))
}
func downloadTicketFile(c *request, _ p.Empty) (v p.Download, err error) {
	v.File, err = ticketFile(c, c.s.db)
	if err != nil {
		return
	}
	v.Data, err = c.s.cfg.Files.Get(c.ctx(), v.File.ID)
	if err != nil || int64(len(v.Data)) != v.File.Size || fmt.Sprintf("%x", digest(string(v.Data))) != v.File.Digest {
		return p.Download{}, fail(503, "file_unavailable", "附件不可用")
	}
	_, err = mutate(c, nil, v.File.ID, func(tx *sql.Tx) (p.Empty, error) {
		f, e := ticketFile(c, tx)
		if e == nil && f.Digest != v.File.Digest {
			e = conflict
		}
		return p.Empty{}, e
	})
	if err != nil {
		return p.Download{}, err
	}
	return
}
