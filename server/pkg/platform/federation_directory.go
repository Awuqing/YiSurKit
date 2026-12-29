package platform

import (
	"database/sql"
	"errors"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/federation"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func (f *loginServices) setupEnterprise(s *Server) error {
	o := federation.OpenIDOptions{
		Issuer: s.env("OIDC_ISSUER"), ClientID: s.env("OIDC_ID"), Clock: s.cfg.Clock,
		Secret: s.env("OIDC_SECRET"), RootPEM: s.env("OIDC_CA_PEM"),
	}
	if raw := s.env("OIDC_EXTRA_ORIGINS"); raw != "" {
		o.ExtraOrigins = strings.Split(raw, ",")
	}
	if o.Issuer != "" || o.ClientID != "" || o.Secret != "" || o.RootPEM != "" || len(o.ExtraOrigins) > 0 {
		idp, err := federation.NewOpenID(o)
		if err != nil || !validRedirect(s.cfg.Origin, s.cfg.Local) {
			return errors.New("请核对 OIDC 身份源和站点来源配置")
		}
		f.oidc, f.issuer = idp, o.Issuer
		f.providers["oidc"] = federation.Provider{Name: "oidc", ClientID: o.ClientID}
	}
	d := federation.DirectoryOptions{
		URL: s.env("LDAP_URL"), BaseDN: s.env("LDAP_BASE_DN"), BindDN: s.env("LDAP_BIND_DN"), BindPassword: s.env("LDAP_BIND_PASSWORD"),
		LoginAttr: s.env("LDAP_LOGIN_ATTR"), SubjectAttr: s.env("LDAP_SUBJECT_ATTR"), RootPEM: s.env("LDAP_CA_PEM"),
	}
	if d != (federation.DirectoryOptions{}) {
		directory, err := federation.NewDirectory(d)
		if err != nil {
			return errors.New("请核对 LDAPS 地址、证书、目录范围和查询账号配置")
		}
		f.directory = directory
	}
	return nil
}

func closeFederation(s *Server) {
	if f := s.federation(); f != nil && f.sso != nil {
		f.sso.stop()
	}
	if f := s.federation(); f != nil && f.oidc != nil {
		f.oidc.Close()
	}
}

func (f *loginServices) enabled(name string) bool {
	if name == "ldap" {
		return f.directory != nil
	}
	_, ok := f.providers[name]
	return ok
}

func (c *request) directorySubject(in p.DirectoryCredentials) (string, error) {
	d := c.s.federation().directory
	if d == nil {
		return "", missing
	}
	if err := c.checkLoginIP(); err != nil {
		return "", err
	}
	if err := c.limit("directory:ip:"+c.ip, 30, 300); err != nil {
		return "", err
	}
	if len(in.Account) > 128 || len(in.Password) > 1024 {
		return "", unauthorized
	}
	key := identity.MAC(c.s.auth.Secret, "directory-account:"+strings.ToLower(strings.TrimSpace(in.Account)))
	if err := c.limit("directory:user:"+key, 8, 300); err != nil {
		return "", err
	}
	// 验证在事务外完成。用户名和密码均不进入票据、审计目标或本地账号表。
	subject, err := d.Authenticate(c.ctx(), in.Account, in.Password)
	if err != nil {
		c.s.auth.Failed(c.ctx(), c.metadata(), "oauth:ldap")
		return "", unauthorized
	}
	return identity.MAC(c.s.auth.Secret, "ldap-subject:"+subject), nil
}

func directoryBind(c *request, in p.DirectoryCredentials) (p.Empty, error) {
	if err := c.confirmedLogin(); err != nil {
		return p.Empty{}, err
	}
	subject, err := c.directorySubject(in)
	if err != nil {
		return p.Empty{}, err
	}
	return mutate(c, nil, "ldap", func(tx *sql.Tx) (p.Empty, error) {
		if err := c.confirmedLogin(); err != nil {
			return p.Empty{}, err
		}
		return p.Empty{}, revisionUpdated(tx.ExecContext(c.ctx(), "INSERT INTO kit_fed_links(provider,subject_hash,user_id,created_at) VALUES(?,?,?,?)",
			"ldap", subject, c.login.UserID, c.now()))
	})
}

func directoryLogin(c *request, in p.DirectoryCredentials) (p.Session, error) {
	subject, err := c.directorySubject(in)
	if err != nil {
		return p.Session{}, err
	}
	var second string
	err = storage.Write(c.ctx(), c.s.db, func(tx *sql.Tx) error {
		if err := c.s.lockSystem(c.ctx(), tx); err != nil {
			return err
		}
		pending := providerIntent{Provider: "ldap", Subject: subject}
		err := c.providerSession(tx, &pending, "")
		if errors.Is(err, factorRequired) {
			second = random(32)
			return c.ticket(tx, "factor", second, pending, 180)
		}
		return err
	})
	if err != nil {
		c.s.auth.Failed(c.ctx(), c.metadata(), "oauth:ldap")
		if errors.Is(err, sql.ErrNoRows) {
			return p.Session{}, unauthorized
		}
		return p.Session{}, err
	}
	if second != "" {
		c.providerCookie("factor", second, 180)
		return p.Session{}, factorRequired
	}
	c.cookie(c.token, identity.Lifetime)
	return c.session, nil
}
