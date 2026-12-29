package notify

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// 测试仅监听回环，用临时证书核实 TLS、信封、主题和正文。不访问真实邮件系统。
func TestMailTLS(t *testing.T) {
	pair := httptest.NewTLSServer(http.NotFoundHandler())
	roots := x509.NewCertPool()
	roots.AddCert(pair.Certificate())
	config := &tls.Config{Certificates: pair.TLS.Certificates, MinVersion: tls.VersionTLS12}
	pair.Close()
	srv, err := tls.Listen("tcp", "127.0.0.1:0", config)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	c := Mail{Address: srv.Addr().String(), From: "sender@example.test", RootCAs: roots}
	msg := Message{To: "recipient@example.test", Subject: "版本通知", Body: "服务已更新"}
	bad := msg
	bad.Subject += "\r\nReply-To: other@example.test"
	if err = c.Send(context.Background(), bad); err == nil {
		t.Fatal("标题含有换行")
	}
	result := make(chan error, 1)
	go func() {
		result <- receive(srv.Accept, msg)
	}()
	if err = c.Send(context.Background(), msg); err != nil {
		t.Fatal(err)
	}
	if err = <-result; err != nil {
		t.Fatal(err)
	}
}

func receive(accept func() (net.Conn, error), msg Message) error {
	conn, err := accept()
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	reader := bufio.NewReader(conn)
	if _, err = fmt.Fprint(conn, "220 test ESMTP\r\n"); err != nil {
		return err
	}
	for _, want := range []string{"EHLO ", "MAIL FROM:<sender@example.test>", "RCPT TO:<" + msg.To + ">", "DATA", "QUIT"} {
		line, err := reader.ReadString('\n')
		if err != nil {
			return err
		}
		if !strings.HasPrefix(line, want) {
			return fmt.Errorf("未收到 %s", want)
		}
		code := 250
		if want == "DATA" {
			if _, err = fmt.Fprint(conn, "354 ready\r\n"); err != nil {
				return err
			}
			var payload strings.Builder
			for {
				line, err = reader.ReadString('\n')
				if err != nil {
					return err
				}
				if line == ".\r\n" {
					break
				}
				payload.WriteString(line)
			}
			if !strings.Contains(payload.String(), "Subject: =?utf-8?") || !strings.Contains(payload.String(), base64.StdEncoding.EncodeToString([]byte(msg.Body))) {
				return fmt.Errorf("中文邮件内容不正确")
			}
		}
		if want == "QUIT" {
			code = 221
		}
		if _, err = fmt.Fprintf(conn, "%d OK\r\n", code); err != nil {
			return err
		}
	}
	return nil
}
