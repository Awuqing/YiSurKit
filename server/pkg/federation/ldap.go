package federation

import (
	"context"
	"crypto/tls"
	"encoding/hex"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/go-ldap/ldap/v3"
)

// DirectoryOptions 只由部署者设置。未配置查询账号时，用户 DN 直接由 uid 和 BaseDN 构造。
type DirectoryOptions struct {
	URL, BaseDN                   string
	BindDN, BindPassword, RootPEM string `json:"-"`
	LoginAttr, SubjectAttr        string
}

func (DirectoryOptions) String() string     { return "DirectoryOptions{redacted}" }
func (o DirectoryOptions) GoString() string { return o.String() }

type Directory struct {
	opts    DirectoryOptions
	address string
	tls     *tls.Config
	base    *ldap.DN
}

func (*Directory) String() string     { return "Directory{redacted}" }
func (d *Directory) GoString() string { return d.String() }

func NewDirectory(o DirectoryOptions) (*Directory, error) {
	u, err := url.Parse(o.URL)
	if err != nil || u.Scheme != "ldaps" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Path != "" && u.Path != "/" || strings.ContainsAny(o.URL, "#\\") || strings.HasSuffix(u.Host, ":") {
		return nil, ErrProvider
	}
	port := 636
	if u.Port() != "" {
		port, err = strconv.Atoi(u.Port())
		if err != nil || port < 1 || port > 65535 {
			return nil, ErrProvider
		}
	}
	if o.LoginAttr == "" {
		o.LoginAttr = "uid"
	}
	if o.SubjectAttr == "" {
		o.SubjectAttr = "entryUUID"
	}
	switch o.LoginAttr {
	case "uid":
	case "sAMAccountName", "userPrincipalName":
		if o.BindDN == "" {
			return nil, ErrProvider
		}
	default:
		return nil, ErrProvider
	}
	if o.SubjectAttr != "entryUUID" && o.SubjectAttr != "objectGUID" || strings.ContainsAny(o.BaseDN+o.BindDN+o.BindPassword, "\x00\r\n") {
		return nil, ErrProvider
	}
	if (o.BindDN == "") != (o.BindPassword == "") || o.BindDN != "" && strings.TrimSpace(o.BindPassword) == "" {
		return nil, ErrProvider
	}
	base, err := ldap.ParseDN(o.BaseDN)
	if err != nil || len(base.RDNs) == 0 {
		return nil, ErrProvider
	}
	if o.BindDN != "" {
		if dn, err := ldap.ParseDN(o.BindDN); err != nil || len(dn.RDNs) == 0 {
			return nil, ErrProvider
		}
	}
	roots, err := rootCertificates(o.RootPEM)
	if err != nil {
		return nil, err
	}
	host := strings.ToLower(u.Hostname())
	return &Directory{opts: o, address: net.JoinHostPort(host, strconv.Itoa(port)), base: base, tls: &tls.Config{
		RootCAs: roots, ServerName: host, MinVersion: tls.VersionTLS12,
	}}, nil
}

// Authenticate 只在单次调用内持有用户密码。目录认证成功后读取不可变 ID，不按目录用户名自动创建或匹配本地用户。
func (d *Directory) Authenticate(ctx context.Context, account, password string) (string, error) {
	if account == "" || len(account) > 128 || !utf8.ValidString(account) || strings.TrimSpace(account) != account || strings.IndexFunc(account, unicode.IsControl) >= 0 ||
		strings.TrimSpace(password) == "" || len(password) > 1024 || strings.ContainsRune(password, 0) {
		return "", ErrProvider
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	conn, err := (&tls.Dialer{Config: d.tls}).DialContext(ctx, "tcp", d.address)
	if err != nil {
		return "", ErrProvider
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if conn.SetDeadline(deadline) != nil {
		return "", ErrProvider
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stop()
	client := ldap.NewConn(conn, true)
	client.SetTimeout(6 * time.Second)
	client.Start()
	defer client.Close()
	filter := "(" + d.opts.LoginAttr + "=" + ldap.EscapeFilter(account) + ")"
	dn := "uid=" + ldap.EscapeDN(account) + "," + d.opts.BaseDN
	var before string
	if d.opts.BindDN != "" {
		if client.Bind(d.opts.BindDN, d.opts.BindPassword) != nil {
			return "", ErrProvider
		}
		dn, before, err = d.find(client, d.opts.BaseDN, ldap.ScopeWholeSubtree, filter)
		if err != nil {
			return "", ErrProvider
		}
	}
	if client.Bind(dn, password) != nil {
		return "", ErrProvider
	}
	// 使用用户权限重读同一个条目，拒绝查找与验证之间发生的身份变更。
	_, id, err := d.find(client, dn, ldap.ScopeBaseObject, filter)
	if err != nil || before != "" && id != before || ctx.Err() != nil {
		return "", ErrProvider
	}
	return strings.Join([]string{d.address, d.base.String(), d.opts.SubjectAttr, id}, "\x00"), nil
}

func (d *Directory) find(c *ldap.Conn, base string, scope int, filter string) (string, string, error) {
	attr := d.opts.SubjectAttr
	result, err := c.Search(ldap.NewSearchRequest(base, scope, ldap.NeverDerefAliases, 2, 4, false, filter, []string{attr}, nil))
	if err != nil || len(result.Entries) != 1 || len(result.Referrals) != 0 {
		return "", "", ErrProvider
	}
	entry := result.Entries[0]
	dn, err := ldap.ParseDN(entry.DN)
	if err != nil || !d.base.AncestorOfFold(dn) {
		return "", "", ErrProvider
	}
	if scope == ldap.ScopeBaseObject {
		want, err := ldap.ParseDN(base)
		if err != nil || !dn.EqualFold(want) {
			return "", "", ErrProvider
		}
	}
	values := entry.GetEqualFoldRawAttributeValues(attr)
	if len(values) != 1 {
		return "", "", ErrProvider
	}
	id := values[0]
	if attr == "entryUUID" {
		if len(id) != 36 || id[8] != '-' || id[13] != '-' || id[18] != '-' || id[23] != '-' {
			return "", "", ErrProvider
		}
		id, err = hex.DecodeString(strings.ReplaceAll(string(id), "-", ""))
	}
	if err != nil || len(id) != 16 || string(id) == string(make([]byte, 16)) {
		return "", "", ErrProvider
	}
	return entry.DN, hex.EncodeToString(id), nil
}
