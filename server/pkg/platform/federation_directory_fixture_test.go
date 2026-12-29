package platform

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/federation"
	ber "github.com/go-asn1-ber/asn1-ber"
	"github.com/golang-jwt/jwt/v5"
)

const (
	sampleBase            = "ou=people,dc=example,dc=test"
	sampleUserDN          = "uid=reader," + sampleBase
	sampleServiceDN       = "cn=search,dc=example,dc=test"
	samplePassword        = "local-directory-example"
	sampleServicePassword = "local-directory-search"
)

type directoryFixture struct{ issuer, ca, directory string }

// 全部连接使用本地临时 TLS 服务，测试证书只有当前模拟客户端信任。
func newDirectoryFixture(t *testing.T) directoryFixture {
	t.Helper()
	signer := must(rsa.GenerateKey(rand.Reader, 2048))
	idp := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		issuer := "https://" + r.Host
		w.Header().Set("Content-Type", "application/json")
		send := func(obj any) { _ = json.NewEncoder(w).Encode(obj) }
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			send(map[string]any{"issuer": issuer, "authorization_endpoint": issuer + "/authorize", "token_endpoint": issuer + "/token", "jwks_uri": issuer + "/keys", "code_challenge_methods_supported": []string{"S256"}, "id_token_signing_alg_values_supported": []string{"RS256"}})
		case "/keys":
			send(map[string]any{"keys": []map[string]string{{"kid": "test-id", "alg": "RS256", "kty": "RSA", "use": "sig", "n": base64.RawURLEncoding.EncodeToString(signer.N.Bytes()), "e": "AQAB"}}})
		case "/token":
			id, secret, ok := r.BasicAuth()
			fields := strings.Split(r.FormValue("code"), ".")
			if !ok || id != "local-oidc" || secret != "local-example" || r.Method != "POST" || r.FormValue("grant_type") != "authorization_code" || !strings.HasSuffix(r.FormValue("redirect_uri"), "/v1/auth/providers/oidc/callback") || len(fields) != 3 ||
				fields[0] != federation.Challenge(r.FormValue("code_verifier")) || len(fields[1]) != 43 {
				w.WriteHeader(400)
				return
			}
			now := time.Now().Unix()
			claims := jwt.MapClaims{"iss": issuer, "aud": id, "iat": now, "exp": now + 600, "sub": "example-directory-user", "nonce": fields[1]}
			switch fields[2] {
			case "nonce":
				claims["nonce"] = "different"
			case "issuer":
				claims["iss"] = "https://elsewhere.example"
			case "audience":
				claims["aud"] = "elsewhere"
			case "expired":
				claims["exp"] = now - 600
			case "party":
				claims["azp"] = "other-client"
			case "missing-party":
				claims["aud"] = []string{id, "other-client"}
			case "subject":
				claims["sub"] = ""
			case "hash":
				claims["at_hash"] = "unrelated"
			}
			token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
			token.Header["kid"] = "test-id"
			raw, err := token.SignedString(signer)
			if err != nil {
				w.WriteHeader(500)
				return
			}
			send(map[string]any{"access_token": "temporary", "expires_in": 600, "token_type": "Bearer", "id_token": raw})
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(idp.Close)
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: idp.Certificate().Raw}))
	listener := must(tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: idp.TLS.Certificates, MinVersion: tls.VersionTLS12}))
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := listener.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(4 * time.Second))
				serveDirectoryExample(c)
			}()
		}
	}()
	t.Cleanup(func() { _ = listener.Close(); wg.Wait() })
	directory := "ldaps://" + listener.Addr().String()
	for key, value := range map[string]string{
		"OIDC_ISSUER": idp.URL, "OIDC_ID": "local-oidc", "OIDC_SECRET": "local-example", "OIDC_CA_PEM": ca, "OIDC_EXTRA_ORIGINS": "",
		"LDAP_URL": directory, "LDAP_BASE_DN": sampleBase, "LDAP_CA_PEM": ca, "LDAP_BIND_DN": "", "LDAP_BIND_PASSWORD": "", "LDAP_LOGIN_ATTR": "", "LDAP_SUBJECT_ATTR": "",
	} {
		t.Setenv("YISURKIT_"+key, value)
	}
	return directoryFixture{idp.URL, ca, directory}
}

// 仅实现测试所需的 Bind 和 Search 应答。字节级检查查询范围、属性与登录名。
func serveDirectoryExample(c net.Conn) {
	octets := func(v string) *ber.Packet {
		return ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, v, "")
	}
	var bound string
	for {
		req, err := ber.ReadPacket(c)
		if err != nil || len(req.Children) != 2 {
			return
		}
		op := req.Children[1]
		send := func(tag ber.Tag, children ...*ber.Packet) {
			packet := ber.NewSequence("")
			packet.AppendChild(req.Children[0])
			body := ber.Encode(ber.ClassApplication, ber.TypeConstructed, tag, nil, "")
			for _, child := range children {
				body.AppendChild(child)
			}
			packet.AppendChild(body)
			_, _ = c.Write(packet.Bytes())
		}
		done := func(tag ber.Tag, status int) {
			send(tag, ber.NewInteger(ber.ClassUniversal, ber.TypePrimitive, ber.TagEnumerated, status, ""), octets(""), octets(""))
		}
		switch op.Tag {
		case 0:
			if len(op.Children) != 3 {
				return
			}
			user, pass := op.Children[1].Data.String(), op.Children[2].Data.String()
			if user == sampleUserDN && pass == samplePassword || user == sampleServiceDN && pass == sampleServicePassword {
				bound = user
				done(1, 0)
			} else {
				bound = ""
				done(1, 49)
			}
		case 3:
			if bound == "" || len(op.Children) != 8 || len(op.Children[6].Children) != 2 || len(op.Children[7].Children) != 1 {
				return
			}
			base, scope := op.Children[0].Data.String(), op.Children[1].Value
			filter := op.Children[6]
			login, value := filter.Children[0].Data.String(), filter.Children[1].Data.String()
			if bound == sampleServiceDN && (base != sampleBase || scope != int64(2)) || bound == sampleUserDN && (base != sampleUserDN || scope != int64(0)) ||
				filter.Tag != 3 || login != "uid" && login != "sAMAccountName" || value != "reader" {
				done(5, 0)
				continue
			}
			attribute := op.Children[7].Children[0].Data.String()
			subject := "ec33d4c9-e1d6-428d-9159-5bb9dd52753a"
			if attribute == "objectGUID" {
				subject = "\x00\x01\x02\x03\x04\x05\x06\x07\x08\x09\n\x0b\x0c\x0d\x0e\x0f"
			}
			list, attr := ber.NewSequence(""), ber.NewSequence("")
			attr.AppendChild(octets(attribute))
			set := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSet, nil, "")
			set.AppendChild(octets(subject))
			attr.AppendChild(set)
			list.AppendChild(attr)
			send(4, octets(sampleUserDN), list)
			done(5, 0)
		default:
			return
		}
	}
}
