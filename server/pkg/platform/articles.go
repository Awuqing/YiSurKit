package platform

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func init() {
	registerModule(moduleSpec{Key: "articles", Title: "文章内容", Description: "编辑、审核、发布和恢复文章",
		Permissions: []p.Permission{{Key: "articles.edit", Name: "撰写和提交文章"}, {Key: "articles.publish", Name: "审核、发布和下架文章", Global: true}},
		Menus:       []p.Menu{moduleMenu("articles", "kit_business", "文章管理", "Articles", "session", 10)},
		Routes: []route{
			endpoint("Articles", "GET", "/articles", "session", "查看文章列表与编辑队列", articles),
			endpoint("Article", "GET", "/articles/{id}", "session", "查看文章内容", readArticle),
			endpoint("SaveArticle", "POST", "/articles", "articles.edit", "保存草稿或提交审核", saveArticle),
			endpoint("PublishArticle", "PUT", "/articles/{id}/publish", "articles.publish", "发布、定时发布或下架", publishArticle),
			endpoint("ArticleHistory", "GET", "/articles/{id}/history", "session", "查看历史版本", articleHistory),
			endpoint("RestoreArticle", "POST", "/articles/{id}/restore", "articles.edit", "从历史版本创建草稿", restoreArticle),
		}, Setup: func(ctx context.Context, s *Server) error { return migrateModule(ctx, s, "articles", articleSchema) }})
}

const articleSchema = `CREATE TABLE kit_articles(
 id VARCHAR(64) PRIMARY KEY,author VARCHAR(128) NOT NULL,revision BIGINT NOT NULL,live_revision BIGINT NOT NULL,
 starts BIGINT NOT NULL,ends BIGINT NOT NULL,pinned INTEGER NOT NULL,state VARCHAR(32) NOT NULL,updated_at BIGINT NOT NULL,
 FOREIGN KEY(author) REFERENCES users(id)
);
CREATE INDEX kit_articles_live ON kit_articles(live_revision,starts);
CREATE TABLE kit_article_versions(
 article_id VARCHAR(64) NOT NULL,version_no BIGINT NOT NULL,action VARCHAR(32) NOT NULL,
 editor VARCHAR(128) NOT NULL,title VARCHAR(180) NOT NULL,category VARCHAR(64) NOT NULL,summary VARCHAR(512) NOT NULL,
 content TEXT NOT NULL,created_at BIGINT NOT NULL,PRIMARY KEY(article_id,version_no),
 FOREIGN KEY(article_id) REFERENCES kit_articles(id) ON DELETE CASCADE
);`

// 编辑中的文章与读者看到的已发布版本使用不同指针。提交新草稿不会改变线上内容。
func articleView(c *request, editorial, body bool) (string, []any, error) {
	projection := "''"
	if body {
		projection = "v.content"
	}
	// 公开署名取首版编辑人。工作交接只更新管理端的负责人。
	author := "JOIN users u ON u.id=a.author"
	if !editorial {
		author = "JOIN kit_article_versions original ON original.article_id=a.id AND original.version_no=1 JOIN users u ON u.id=original.editor"
	}
	q := `SELECT a.id,v.title,v.category,` + projection + `,v.summary,u.id AS author,u.display_name,`
	if editorial {
		q += "a.state,a.revision"
	} else {
		q += "'published' AS state,a.live_revision AS revision"
	}
	q += `,a.live_revision,a.starts,a.ends,a.pinned,v.created_at FROM kit_articles a ` + author + ` JOIN kit_article_versions v ON v.article_id=a.id AND v.version_no=`
	if !editorial {
		return q + "a.live_revision WHERE a.live_revision>0 AND a.starts<=? AND (a.ends=0 OR a.ends>?)", []any{c.now(), c.now()}, nil
	}
	if c.allowed("articles.publish") {
		return q + "a.revision WHERE a.state<>'recycled'", nil, nil
	}
	if c.allowed("articles.edit") {
		return q + "a.revision WHERE a.state<>'recycled' AND a.author=?", []any{c.login.UserID}, nil
	}
	return "", nil, denied
}
func articleScan(now int64) func(scanner) (p.Article, error) {
	return func(r scanner) (v p.Article, e error) {
		e = r.Scan(&v.ID, &v.Title, &v.Category, &v.Body, &v.Summary, &v.Author, &v.AuthorName, &v.State, &v.Revision, &v.Published, &v.Starts, &v.Ends, &v.Pinned, &v.UpdatedAt)
		if v.State == "published" {
			if v.Starts > now {
				v.State = "scheduled"
			} else if v.Ends != 0 && v.Ends <= now {
				v.State = "expired"
			}
		}
		return
	}
}
func articles(c *request, in p.ArticleQuery) (v p.Articles, err error) {
	q, args, err := articleView(c, in.Editorial, false)
	if err != nil {
		return v, err
	}
	if in.Mine {
		q += " AND u.id=?"
		args = append(args, c.login.UserID)
	}
	if in.Keyword != "" {
		q += " AND (replace(lower(v.title),lower(?),'')<>lower(v.title) OR replace(lower(v.summary),lower(?),'')<>lower(v.summary))"
		args = append(args, in.Keyword, in.Keyword)
	}
	if in.Category != "" {
		q += " AND v.category=?"
		args = append(args, in.Category)
	}
	if in.Editorial && in.State != "" {
		switch in.State {
		case "published":
			q += " AND a.state='published' AND a.starts<=? AND (a.ends=0 OR a.ends>?)"
			args = append(args, c.now(), c.now())
		case "scheduled":
			q += " AND a.state='published' AND a.starts>?"
			args = append(args, c.now())
		case "expired":
			q += " AND a.state='published' AND a.ends<>0 AND a.ends<=?"
			args = append(args, c.now())
		default:
			q += " AND a.state=?"
			args = append(args, in.State)
		}
	}
	v.Items, v.Total, err = page(c, in.Page, q+" ORDER BY a.pinned DESC,v.created_at DESC,a.id", args, articleScan(c.now()))
	return
}
func currentArticle(c *request, db reader, id string, edit bool) (p.Article, error) {
	q, args, e := articleView(c, edit, true)
	if e != nil {
		return p.Article{}, e
	}
	return articleScan(c.now())(db.QueryRowContext(c.ctx(), q+" AND a.id=?", append(args, id)...))
}
func readArticle(c *request, in p.ArticleRead) (p.Article, error) {
	return currentArticle(c, c.s.db, c.path("id"), in.Editorial)
}
func validContent(text string, limit int) bool {
	return strings.TrimSpace(text) != "" && utf8.ValidString(text) && len(text) <= limit && !strings.ContainsRune(text, 0)
}
func articleInput(in p.ArticleChange) bool {
	return textOK(in.Title, 160) && textOK(in.Category, 64) && validContent(in.Body, 60000) && (in.Summary == "" || textOK(in.Summary, 400))
}
func writeArticle(c *request, tx *sql.Tx, in p.ArticleChange) (p.Article, error) {
	var v p.Article
	var err error
	if in.Revision == 0 {
		v.ID, v.Author = in.ID, c.login.UserID
		if _, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_articles VALUES(?,?,0,0,0,0,0,'draft',?)", in.ID, v.Author, c.now()); err != nil {
			return v, err
		}
	} else {
		v, err = currentArticle(c, tx, in.ID, true)
		if err != nil {
			return v, err
		}
		if in.Revision != v.Revision {
			return v, conflict
		}
	}
	state := "draft"
	switch in.Action {
	case "submit":
		state = "pending"
	case "publish":
		if !c.allowed("articles.publish") {
			return v, denied
		}
		v.Starts, v.Ends, v.Pinned = in.Starts, in.Ends, in.Pinned
		if v.Starts == 0 {
			v.Starts = c.now()
		}
		if v.Starts < 0 || v.Ends != 0 && v.Ends <= max(c.now(), v.Starts) {
			return v, bad("expiry")
		}
		v.Published = v.Revision + 1
		state = "published"
	case "withdraw":
		if !c.allowed("articles.publish") || v.Published == 0 {
			return v, denied
		}
		v.Published = 0
		v.Starts = 0
		v.Ends = 0
		v.Pinned = false
		state = "archived"
	case "return":
		if !c.allowed("articles.publish") || v.State != "pending" {
			return v, conflict
		}
	case "draft", "restore":
	default:
		return v, bad("action")
	}
	if !articleInput(in) {
		return v, bad("article")
	}
	if err = identity.Updated(tx.ExecContext(c.ctx(), "UPDATE kit_articles SET revision=revision+1,live_revision=?,starts=?,ends=?,pinned=?,state=?,updated_at=? WHERE id=? AND revision=?", v.Published, v.Starts, v.Ends, v.Pinned, state, c.now(), v.ID, in.Revision)); err != nil {
		return v, err
	}
	if _, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_article_versions VALUES(?,?,?,?,?,?,?,?,?)", v.ID, in.Revision+1, in.Action, c.login.UserID, in.Title, in.Category, in.Summary, in.Body, c.now()); err != nil {
		return v, err
	}
	if v.Author != c.login.UserID {
		if err = c.s.inbox(c.ctx(), tx, v.Author, "articles", "文章审核状态已更新", in.Title, "/articles"); err != nil {
			return v, err
		}
	}
	return currentArticle(c, tx, v.ID, true)
}
func saveArticle(c *request, in p.ArticleChange) (p.Article, error) {
	if !slices.Contains([]string{"draft", "submit"}, in.Action) || in.Revision < 0 || (in.ID == "") != (in.Revision == 0) {
		return p.Article{}, bad("article")
	}
	if in.ID == "" {
		in.ID = identity.ID()
	}
	return mutate(c, in, in.ID, func(tx *sql.Tx) (p.Article, error) { return writeArticle(c, tx, in) })
}
func publishArticle(c *request, v p.ArticlePublication) (p.Article, error) {
	in := p.ArticleChange{ID: c.path("id"), Revision: v.Revision, Action: v.Action, Starts: v.Starts, Ends: v.Ends, Pinned: v.Pinned}
	if in.Revision <= 0 || !slices.Contains([]string{"publish", "withdraw", "return"}, in.Action) {
		return p.Article{}, bad("article")
	}
	return mutate(c, in, in.ID, func(tx *sql.Tx) (p.Article, error) {
		v, err := currentArticle(c, tx, in.ID, true)
		if err != nil {
			return v, err
		}
		in.Title, in.Body, in.Summary, in.Category = v.Title, v.Body, v.Summary, v.Category
		return writeArticle(c, tx, in)
	})
}
func articleHistory(c *request, in p.Page) (out p.ArticleVersions, err error) {
	id := c.path("id")
	if _, err = currentArticle(c, c.s.db, id, true); err != nil {
		return
	}
	out.Items, out.Total, err = page(c, in, "SELECT v.version_no,u.display_name,v.action,v.title,v.created_at FROM kit_article_versions v JOIN users u ON u.id=v.editor WHERE v.article_id=? ORDER BY v.version_no DESC", []any{id}, func(row scanner) (v p.ArticleVersion, e error) {
		e = row.Scan(&v.Revision, &v.Editor, &v.Action, &v.Title, &v.Time)
		return
	})
	return
}
func restoreArticle(c *request, in p.ArticleRestore) (p.Article, error) {
	id := c.path("id")
	return mutate(c, in, id, func(tx *sql.Tx) (p.Article, error) {
		if in.Revision <= 0 || in.Version <= 0 || in.Version >= in.Revision {
			return p.Article{}, bad("revision")
		}
		v := p.ArticleChange{ID: id, Revision: in.Revision, Action: "restore"}
		if _, err := currentArticle(c, tx, id, true); err != nil {
			return p.Article{}, err
		}
		if err := tx.QueryRowContext(c.ctx(), "SELECT title,category,summary,content FROM kit_article_versions WHERE article_id=? AND version_no=?", id, in.Version).Scan(&v.Title, &v.Category, &v.Summary, &v.Body); err != nil {
			return p.Article{}, err
		}
		return writeArticle(c, tx, v)
	})
}
