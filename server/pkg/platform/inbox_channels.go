package platform

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/notify"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const smsMappingSchema = `
CREATE TABLE kit_message_sms(
 route VARCHAR(32) NOT NULL,template_key VARCHAR(128) NOT NULL,version_no INTEGER NOT NULL,
 vendor VARCHAR(32) NOT NULL,sms_sign VARCHAR(128) NOT NULL,provider_id VARCHAR(96) NOT NULL,
 enabled INTEGER NOT NULL,revision BIGINT NOT NULL,updated_at BIGINT NOT NULL,
 PRIMARY KEY(route,template_key,version_no)
);
`

func noticeChannelsInfo(c *request, _ p.Empty) (out p.NotifyChannels, err error) {
	s := c.s
	for _, channel := range s.availableChannels() {
		for _, route := range []string{channel, channel + "_backup"} {
			sender := s.cfg.Senders[route]
			if sender == nil && route != "inbox" {
				continue
			}
			v := p.NotifyChannel{Channel: channel, Route: route, Backup: route != channel, Receipt: len(s.messages().receiptKeys[route]) != 0, Transport: "sender"}
			switch sender.(type) {
			case notify.Gateway, *notify.Gateway:
				v.Transport = "relay"
			case notify.Mail, *notify.Mail:
				v.Transport = "smtp"
			case nil:
				v.Transport = "inbox"
			}
			if channel == "sms" && !s.cfg.Local {
				v.Vendor = s.env("NOTIFY_" + strings.ToUpper(route) + "_VENDOR")
			}
			out.Items = append(out.Items, v)
		}
	}
	return
}

const mappingQuery = `SELECT route,template_key,version_no,vendor,sms_sign,provider_id,enabled,revision,updated_at FROM kit_message_sms`
const mappingMatch = ` WHERE route=? AND template_key=? AND version_no=?`

func scanMapping(row scanner) (v p.SMSMapping, err error) {
	err = row.Scan(&v.Route, &v.Template, &v.Version, &v.Vendor, &v.Signature, &v.ProviderID, &v.Enabled, &v.Revision, &v.UpdatedAt)
	return
}
func listSMSMappings(c *request, in p.Page) (v p.SMSMappings, err error) {
	v.Items, v.Total, err = page(c, in, mappingQuery+" ORDER BY updated_at DESC,template_key,version_no DESC,route", nil, scanMapping)
	return
}

var providerTemplateID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,96}$`)
var providerSignature = regexp.MustCompile(`^[\p{Han}A-Za-z0-9 _·（）()-]{1,64}$`)

func saveSMSMapping(c *request, in p.SMSMapping) (p.SMSMapping, error) {
	if in.Route != "sms" && in.Route != "sms_backup" || in.Enabled && c.s.cfg.Senders[in.Route] == nil || !validKey(in.Template) || in.Version < 1 || in.Revision < 0 ||
		(in.Vendor != "aliyun" && in.Vendor != "tencent") || !providerTemplateID.MatchString(in.ProviderID) || !providerSignature.MatchString(in.Signature) || strings.TrimSpace(in.Signature) != in.Signature {
		return in, bad("mapping")
	}
	if vendor := c.s.env("NOTIFY_" + strings.ToUpper(in.Route) + "_VENDOR"); in.Enabled && !c.s.cfg.Local && vendor != "" && in.Vendor != vendor {
		return in, bad("vendor")
	}
	return mutate(c, nil, in.Template, func(tx *sql.Tx) (p.SMSMapping, error) {
		if err := c.confirmedLogin(); err != nil {
			return in, err
		}
		var published bool
		if err := tx.QueryRowContext(c.ctx(), "SELECT published FROM kit_message_templates WHERE template_key=? AND version_no=?", in.Template, in.Version).Scan(&published); err != nil {
			return in, err
		}
		if !published {
			return in, bad("version")
		}
		in.UpdatedAt = c.now()
		if in.Revision == 0 {
			in.Revision = 1
			_, err := tx.ExecContext(c.ctx(), `INSERT INTO kit_message_sms(route,template_key,version_no,vendor,sms_sign,provider_id,enabled,revision,updated_at) VALUES(?,?,?,?,?,?,?,?,?)`, in.Route, in.Template, in.Version, in.Vendor, in.Signature, in.ProviderID, in.Enabled, in.Revision, in.UpdatedAt)
			if err != nil && storage.IsUniqueViolation(err) {
				return in, conflict
			}
			return in, err
		}
		err := identity.Updated(tx.ExecContext(c.ctx(), `UPDATE kit_message_sms SET vendor=?,sms_sign=?,provider_id=?,enabled=?,revision=revision+1,updated_at=?`+mappingMatch+" AND revision=?", in.Vendor, in.Signature, in.ProviderID, in.Enabled, in.UpdatedAt, in.Route, in.Template, in.Version, in.Revision))
		in.Revision++
		return in, err
	})
}

// 以发布时的模板版本匹配厂商模板。已停用映射不可降级到其他模板或普通正文。
func (s *Server) noticeSMS(ctx context.Context, db reader, plan announcementPayload, route string) (*notify.SMSRoute, bool, error) {
	prefix := "NOTIFY_" + strings.ToUpper(route)
	vendor := ""
	if !s.cfg.Local {
		vendor = s.env(prefix + "_VENDOR")
	}
	var data notify.SMSRoute
	if plan.Input.Template != "" && plan.Input.Version > 0 {
		m, err := scanMapping(db.QueryRowContext(ctx, mappingQuery+mappingMatch, route, plan.Input.Template, plan.Input.Version))
		if expected, pinned := plan.SMSRevisions[route]; pinned && (err == nil || errors.Is(err, sql.ErrNoRows)) && expected != m.Revision {
			return nil, false, nil
		}
		switch {
		case err == nil:
			if !m.Enabled || vendor != "" && vendor != m.Vendor {
				return nil, false, nil
			}
			data = notify.SMSRoute{Vendor: m.Vendor, Signature: m.Signature, Template: m.ProviderID}
		case !errors.Is(err, sql.ErrNoRows):
			return nil, false, err
		}
	}
	if data.Vendor == "" {
		if vendor == "" {
			return nil, true, nil
		}
		key := strings.ToUpper(strings.ReplaceAll(plan.Input.Template, "-", "_"))
		template := s.env(prefix + "_TEMPLATE_" + key)
		if key == "" || template == "" {
			return nil, false, nil
		}
		data = notify.SMSRoute{Vendor: vendor, Signature: s.env(prefix + "_SIGNATURE"), Template: template}
	}
	for _, name := range plan.Template.Variables {
		for _, param := range plan.Input.Values {
			if param.Name == name {
				data.Parameters = append(data.Parameters, param.Value)
				break
			}
		}
	}
	return &data, true, nil
}
