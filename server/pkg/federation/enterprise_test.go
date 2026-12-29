package federation

import (
	"fmt"
	"strings"
	"testing"
)

func TestEnterpriseSettings(t *testing.T) {
	const example = "fixture-service-password"
	for _, bad := range []string{"http://auth.example", "https://host:0", "https://host:65536", "https://account@example", "https://host/test?key=1", "https://host#fragment", "https://host/space here"} {
		if idp, err := NewOpenID(OpenIDOptions{ClientID: "example", Secret: example, Issuer: bad}); err == nil || idp != nil {
			t.Fatal("OIDC 应拒绝无效来源")
		}
	}
	o := OpenIDOptions{Issuer: "https://login.example/test", ClientID: "example", Secret: example, ExtraOrigins: []string{"https://keys.example"}}
	idp, err := NewOpenID(o)
	if err != nil {
		t.Fatal(err)
	}
	defer idp.Close()
	for _, edit := range []func(*OpenIDOptions){
		func(x *OpenIDOptions) { x.ClientID = "" },
		func(x *OpenIDOptions) { x.RootPEM = "unknown" },
		func(x *OpenIDOptions) { x.Secret = "" },
		func(x *OpenIDOptions) { x.ExtraOrigins = []string{"https://extra.example/path"} },
	} {
		in := o
		edit(&in)
		if _, err = NewOpenID(in); err == nil {
			t.Fatal("不完整的 OIDC 配置通过校验")
		}
	}
	d := DirectoryOptions{URL: "ldaps://directory.example", BaseDN: "dc=example,dc=test", BindDN: "cn=search,dc=example,dc=test", BindPassword: example}
	directory, err := NewDirectory(d)
	if err != nil {
		t.Fatal(err)
	}
	for _, edit := range []func(*DirectoryOptions){
		func(x *DirectoryOptions) { x.URL = "ldap://directory.example" },
		func(x *DirectoryOptions) { x.URL = "ldaps://directory.example:0" },
		func(x *DirectoryOptions) { x.URL = "ldaps://directory.example/dc=company" },
		func(x *DirectoryOptions) { x.RootPEM = "unknown" },
		func(x *DirectoryOptions) { x.BaseDN = "" },
		func(x *DirectoryOptions) { x.BindDN = "" },
		func(x *DirectoryOptions) { x.BindPassword = "  " },
		func(x *DirectoryOptions) { x.LoginAttr = "cn" },
		func(x *DirectoryOptions) { x.SubjectAttr = "mail" },
		func(x *DirectoryOptions) { x.BindDN = ""; x.BindPassword = ""; x.LoginAttr = "sAMAccountName" },
	} {
		in := d
		edit(&in)
		if _, err = NewDirectory(in); err == nil {
			t.Fatal("不完整的目录配置通过校验")
		}
	}
	for _, item := range []any{o, d, idp, directory} {
		if strings.Contains(fmt.Sprintf("%+v %#v", item, item), example) {
			t.Fatal("配置格式化包含凭据")
		}
	}
}
