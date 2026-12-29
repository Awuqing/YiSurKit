package platform

import (
	"database/sql"
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

var messageVariable = regexp.MustCompile(`\{\{([a-z][a-z0-9_-]{0,62})\}\}`)

func validNoticeText(subject, body string) bool {
	return textOK(subject, 160) && len(body) <= 8192 && strings.TrimSpace(body) != "" && !strings.ContainsRune(body, 0)
}
func validateNoticeTemplate(v p.NoticeTemplate) error {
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

func listNoticeTemplates(c *request, in p.Page) (out p.NoticeTemplates, err error) {
	out.Items, out.Total, err = page(c, in, "SELECT payload FROM kit_message_templates ORDER BY created_at DESC,template_key,version_no DESC", nil, func(row scanner) (v p.NoticeTemplate, err error) {
		var data string
		if err = row.Scan(&data); err == nil {
			err = json.Unmarshal([]byte(data), &v)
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
		in.Version++
		in.CreatedAt = c.now()
		_, err := tx.ExecContext(c.ctx(), `INSERT INTO kit_message_templates(template_key,version_no,published,created_at,payload) VALUES(?,?,?,?,?)`, in.Key, in.Version, in.Published, in.CreatedAt, encoded(in))
		return in, err
	})
}
