package platform

import (
	"database/sql"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
)

func init() {
	registerHandover("articles", "articles", assignmentList("articles.edit",
		"SELECT id,revision FROM kit_articles WHERE author=? AND state<>'recycled' ORDER BY id", "接收人需要文章编辑权限"), moveArticles)
	registerHandover("tickets", "tickets", assignmentList("tickets.manage",
		"SELECT id,revision FROM kit_tickets WHERE agent=? AND state NOT IN ('closed','resolved') ORDER BY id", "接收人需要工单处理权限"), moveTickets)
	registerHandover("documents", "designer", assignmentList("designer.build",
		"SELECT doc_key,revision FROM kit_designer_docs WHERE author_id=? ORDER BY doc_key", "接收人需要表单与报表设计权限"), moveDocuments)
	registerHandover("leaders", "organization", leaderItems, moveLeaders)
}
func leaderItems(c *request, db reader, source, target string) ([]handoverItem, string, error) {
	items, err := listWork(c, db, source, "SELECT team_key,revision FROM kit_teams WHERE leader_id=? ORDER BY team_key")
	if err != nil || len(items) == 0 {
		return items, "", err
	}
	var missing bool
	err = db.QueryRowContext(c.ctx(), `SELECT EXISTS(SELECT 1 FROM kit_teams t WHERE t.leader_id=?
        AND NOT EXISTS(SELECT 1 FROM kit_team_members m WHERE m.team_key=t.team_key AND m.user_id=?))`, source, target).Scan(&missing)
	if missing {
		return items, "请先将接收人加入对应岗位、用户组或部门负责人名单，核对权限后再交接", nil
	}
	return items, "", err
}
func moveLeaders(c *request, tx *sql.Tx, source, target string, items []handoverItem) error {
	for _, v := range items {
		if err := identity.Updated(tx.ExecContext(c.ctx(), `UPDATE kit_teams SET leader_id=?,revision=revision+1 WHERE team_key=? AND leader_id=? AND revision=?
            AND EXISTS(SELECT 1 FROM kit_team_members WHERE team_key=? AND user_id=?)`, target, v.ID, source, v.Revision, v.ID, target)); err != nil {
			return err
		}
	}
	return nil
}
func moveArticles(c *request, tx *sql.Tx, source, target string, items []handoverItem) error {
	for _, v := range items {
		if err := identity.Updated(tx.ExecContext(c.ctx(), "UPDATE kit_articles SET author=?,revision=revision+1,updated_at=? WHERE id=? AND author=? AND revision=?", target, c.now(), v.ID, source, v.Revision)); err != nil {
			return err
		}
		if err := identity.Updated(tx.ExecContext(c.ctx(), `INSERT INTO kit_article_versions(article_id,version_no,action,editor,title,category,summary,content,created_at)
            SELECT article_id,version_no+1,'handover',?,title,category,summary,content,? FROM kit_article_versions WHERE article_id=? AND version_no=?`, c.login.UserID, c.now(), v.ID, v.Revision)); err != nil {
			return err
		}
	}
	return nil
}
func moveDocuments(c *request, tx *sql.Tx, source, target string, items []handoverItem) error {
	for _, v := range items {
		d, err := readDesign(c.ctx(), tx, v.ID)
		if err != nil {
			return err
		}
		if d.author != source || d.draft.Revision != v.Revision {
			return conflict
		}
		d.draft.Revision++
		if err = identity.Updated(tx.ExecContext(c.ctx(), "UPDATE kit_designer_docs SET author_id=?,draft_body=?,revision=revision+1,modified_at=? WHERE doc_key=? AND author_id=? AND revision=?", target, encoded(d.draft), c.now(), v.ID, source, v.Revision)); err != nil {
			return err
		}
	}
	return nil
}
func moveTickets(c *request, tx *sql.Tx, source, target string, items []handoverItem) error {
	for _, v := range items {
		if err := identity.Updated(tx.ExecContext(c.ctx(), "UPDATE kit_tickets SET agent=?,updated_at=?,revision=revision+1 WHERE id=? AND agent=? AND revision=?", target, c.now(), v.ID, source, v.Revision)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(c.ctx(), "INSERT INTO kit_ticket_entries VALUES(?,?,?,'handover','','','','',?)", v.ID, v.Revision+1, c.login.UserID, c.now()); err != nil {
			return err
		}
	}
	return nil
}
