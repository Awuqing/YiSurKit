package cluster

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func testCertificate(t *testing.T, name string, usage x509.ExtKeyUsage) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: cert}, pool
}

// loopbackDNS 用 net.Pipe 模拟服务发现。只为 A 查询返回 127.0.0.1，无外部 DNS 请求。
func loopbackDNS(context.Context, string, string) (net.Conn, error) {
	client, server := net.Pipe()
	go func() {
		defer server.Close()
		var size uint16
		if binary.Read(server, binary.BigEndian, &size) != nil || size < 17 {
			return
		}
		msg := make([]byte, int(size))
		if _, err := io.ReadFull(server, msg); err != nil {
			return
		}
		end := bytes.IndexByte(msg[12:], 0)
		if end < 0 || end+17 > len(msg) {
			return
		}
		msg = msg[:end+17]
		msg[2], msg[3] = 0x81, 0x80
		clear(msg[6:12])
		if binary.BigEndian.Uint16(msg[len(msg)-4:]) == 1 {
			msg[7] = 1
			msg = append(msg, 0xc0, 0x0c, 0, 1, 0, 1, 0, 0, 0, 15, 0, 4, 127, 0, 0, 1)
		}
		_, _ = server.Write(binary.BigEndian.AppendUint16(nil, uint16(len(msg))))
		_, _ = server.Write(msg)
	}()
	return client, nil
}

func TestDNSMutualTLS(t *testing.T) {
	const name = "catalog.work.svc.cluster.test"
	serverCert, serverRoots := testCertificate(t, name, x509.ExtKeyUsageServerAuth)
	clientCert, clientRoots := testCertificate(t, "frontend", x509.ExtKeyUsageClientAuth)
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil || host != name || r.TLS.ServerName != name || len(r.TLS.VerifiedChains) == 0 ||
			r.TLS.VerifiedChains[0][0].Subject.CommonName != "frontend" {
			t.Error("服务名、SNI 或 mTLS 客户端身份不匹配")
		}
		w.WriteHeader(204)
	}))
	s.TLS = &tls.Config{
		Certificates: []tls.Certificate{serverCert}, ClientCAs: clientRoots,
		ClientAuth: tls.RequireAndVerifyClientCert, MinVersion: tls.VersionTLS12,
	}
	s.StartTLS()
	defer s.Close()
	_, portText, err := net.SplitHostPort(s.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	tlsConf := &tls.Config{RootCAs: serverRoots, Certificates: []tls.Certificate{clientCert}}
	d := DNS{Name: name + ".", Port: port, Resolver: &net.Resolver{PreferGo: true, Dial: loopbackDNS}}
	c := clientFor(t, Options{Discovery: d, TLSConfig: tlsConf})
	for _, method := range []string{"GET", "POST"} {
		resp, err := c.Do(request(method))
		consume(t, resp, err)
		if resp.StatusCode != 204 {
			t.Fatal("握手未成功")
		}
	}
	if c.Stats().Instances[0].Address != s.URL || tlsConf.ServerName != "" || tlsConf.MinVersion != 0 {
		t.Fatal("地址解析失败或调用方配置被改写")
	}
}
