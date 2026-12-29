package platform

import (
	"database/sql"
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

var messageVariable = regexp.MustCompile(`\{\{([a-z][a-z0-9_-]{0,62})\}\}`)

func validNoticeText(subject, body string) bool {
	return textOK(subject, 160) && len(body) <= 8192 && strings.TrimSpace(body) != "" && !strings.ContainsRune(body, 0)
}
func validateNoticeTemplate(v p.NoticeTemplate) error {
	if v.Key == designerReminderKey && (v.Kind != "designer" || len(v.Variables) > 0 || strings.Contains(encoded(v), "{{")) {
		return fail(400, "report_template", "报表提醒只能用固定文字，请移除变量并使用报表订阅分类")
	}
	if !validKey(v.Key) || !validKey(v.Kind) || v.Kind == "security" || len(v.Variables) > 20 || len(v.Variants) > 20 || len(encoded(v)) > 48000 {
		return bad("template")
	}
	vars := map[string]bool{"user": true}
	for _, name := range v.Variables {
		if vars[name] || !validKey(name) {
			return bad("variables")
		}
		vars[name] = true
	}
	seen := map[string]bool{}
	for _, variant := range append([]p.NoticeVariant{{Subject: v.Subject, Body: v.Body}}, v.Variants...) {
		key := variant.Language + "_" + variant.Channel
		if seen[key] || variant.Channel != "" && !slices.Contains(noticeChannels, variant.Channel) || variant.Language != "" && variant.Language != "zh-CN" && variant.Language != "en-US" || !validNoticeText(variant.Subject, variant.Body) {
			return bad("template")
		}
		seen[key] = true
		valid := true
		remaining := messageVariable.ReplaceAllStringFunc(variant.Subject+"\n"+variant.Body, func(token string) string {
			if !vars[token[2:len(token)-2]] {
				valid = false
			}
			return ""
		})
		if !valid || strings.Contains(remaining, "{{") || strings.Contains(remaining, "}}") {
			return fail(400, "undeclared_variable", "请检查双花括号与模板中声明的变量")
		}
	}
	return nil
}
func renderNotice(v p.NoticeTemplate, values []p.NoticeValue, channel, lang, name string) (p.NoticeVariant, error) {
	result := p.NoticeVariant{Subject: v.Subject, Body: v.Body, Channel: channel, Language: lang}
	best := 0
	for _, alt := range v.Variants {
		if alt.Channel != "" && alt.Channel != channel || alt.Language != "" && alt.Language != lang {
			continue
		}
		weight := 0
		if alt.Language != "" {
			weight++
		}
		if alt.Channel != "" {
			weight += 2
		}
		if weight > best {
			best = weight
			result.Subject, result.Body = alt.Subject, alt.Body
		}
	}
	if len(v.Variables) != len(values) {
		return result, bad("variables")
	}
	args := map[string]string{"user": name}
	for _, entry := range values {
		if _, ok := args[entry.Name]; ok || !slices.Contains(v.Variables, entry.Name) || !textOK(entry.Value, 512) {
			return result, bad("variables")
		}
		args[entry.Name] = entry.Value
	}
	replace := func(token string) string { return args[token[2:len(token)-2]] }
	result.Subject = messageVariable.ReplaceAllStringFunc(result.Subject, replace)
	result.Body = messageVariable.ReplaceAllStringFunc(result.Body, replace)
	if !validNoticeText(result.Subject, result.Body) {
		return result, bad("message")
	}
	return result, nil
}
func previewNotice(c *request, in p.NoticePreview) (p.NoticeVariant, error) {
	if err := validateNoticeTemplate(in.Template); err != nil {
		return p.NoticeVariant{}, err
	}
	return renderNotice(in.Template, in.Values, in.Channel, in.Language, c.session.User.Name)
}

func testNotice(c *request, in p.NoticeTest) (p.Announcement, error) {
	if !slices.Contains(c.s.availableChannels(), in.Channel) || (in.Language != "zh-CN" && in.Language != "en-US") {
		return p.Announcement{}, bad("channel")
	}
	if _, err := previewNotice(c, in.NoticePreview); err != nil {
		return p.Announcement{}, err
	}
	if err := c.limit("messages:test:"+c.login.UserID, 10, 60); err != nil {
		return p.Announcement{}, err
	}
	input := p.AnnouncementInput{EventID: in.EventID, Audience: "self", Kind: in.Template.Kind, Channels: []string{in.Channel}, Template: in.Template.Key, Subject: in.Template.Subject, Values: in.Values}
	id := identity.ID()
	result, err := mutate(c, nil, id, func(tx *sql.Tx) (p.Announcement, error) {
		return c.s.issueMessage(c.ctx(), tx, c, c.login.UserID, id, input, &in)
	})
	if err == nil {
		c.s.Wake()
	}
	return result, err
}

func listNoticeTemplates(c *request, in p.Page) (out p.NoticeTemplates, err error) {
	return templatesFor(c, in, "", nil)
}
func noticeTemplateVersions(c *request, in p.Page) (p.NoticeTemplates, error) {
	key := c.path("key")
	if !validKey(key) {
		return p.NoticeTemplates{}, bad("key")
	}
	return templatesFor(c, in, " WHERE t.template_key=?", []any{key})
}
func noticeCatalog(c *request, in p.NoticeCatalogQuery) (p.NoticeTemplates, error) {
	where := " WHERE t.published=1 AND NOT EXISTS(SELECT 1 FROM kit_message_templates f WHERE f.template_key=t.template_key AND f.published=1 AND f.version_no>t.version_no)"
	var args []any
	if word := strings.TrimSpace(in.Word); word != "" {
		where += " AND replace(t.template_key,?,'')<>t.template_key"
		args = append(args, word)
	}
	return templatesFor(c, in.Page, where, args)
}
func templatesFor(c *request, in p.Page, where string, args []any) (out p.NoticeTemplates, err error) {
	q := "SELECT t.payload,(SELECT max(h.version_no) FROM kit_message_templates h WHERE h.template_key=t.template_key) AS head_version FROM kit_message_templates t" + where + " ORDER BY t.created_at DESC,t.template_key,t.version_no DESC"
	out.Items, out.Total, err = page(c, in, q, args, func(row scanner) (v p.NoticeTemplate, err error) {
		var data string
		var version int
		if err = row.Scan(&data, &version); err == nil {
			err = json.Unmarshal([]byte(data), &v)
			v.HeadVersion = version
		}
		return
	})
	return
}
func saveNoticeTemplate(c *request, in p.NoticeTemplate) (p.NoticeTemplate, error) {
	if err := validateNoticeTemplate(in); err != nil {
		return p.NoticeTemplate{}, err
	}
	return mutate(c, nil, in.Key, func(tx *sql.Tx) (p.NoticeTemplate, error) {
		var latest int
		if err := tx.QueryRowContext(c.ctx(), "SELECT coalesce(max(version_no),0) FROM kit_message_templates WHERE template_key=?", in.Key).Scan(&latest); err != nil {
			return p.NoticeTemplate{}, err
		}
		if latest != in.Version {
			return p.NoticeTemplate{}, conflict
		}
		in.HeadVersion = 0
		in.Version++
		in.CreatedAt = c.now()
		_, err := tx.ExecContext(c.ctx(), `INSERT INTO kit_message_templates(template_key,version_no,published,created_at,payload) VALUES(?,?,?,?,?)`, in.Key, in.Version, in.Published, in.CreatedAt, encoded(in))
		return in, err
	})
}
