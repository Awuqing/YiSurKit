// Package notify 提供短信网关、Webhook 和 TLS 邮件投递。站内信由业务事务写入。
package notify

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/url"
	"strings"
	"time"
)

type Message struct {
	ID      string `json:"id"`
	To      string `json:"to"`
	Subject string `json:"subject"`
	Body    string `json:"body"`
}
type Sender interface {
	Send(context.Context, Message) error
}
type SenderFunc func(context.Context, Message) error

func (f SenderFunc) Send(ctx context.Context, m Message) error { return f(ctx, m) }

var ErrDelivery = errors.New("通知投递失败")

type Gateway struct {
	URL, Token string
	Transport  http.RoundTripper
}

func (g Gateway) Send(ctx context.Context, m Message) error {
	u, err := url.Parse(g.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return ErrDelivery
	}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.URL, bytes.NewReader(data))
	if err != nil {
		return ErrDelivery
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", m.ID)
	if g.Token != "" {
		req.Header.Set("Authorization", "Bearer "+g.Token)
	}
	cl := http.Client{Transport: g.Transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := cl.Do(req)
	if err != nil {
		return ErrDelivery
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return ErrDelivery
	}
	return nil
}

type Mail struct {
	Address, From, Username, Password string
	RootCAs                           *x509.CertPool // 私有邮件服务器可传入受信任的 CA 集合，默认使用系统证书。
}

func (m Mail) Send(ctx context.Context, v Message) error {
	host, _, err := net.SplitHostPort(m.Address)
	if err != nil || host == "" || strings.ContainsAny(v.Subject, "\r\n") {
		return ErrDelivery
	}
	from, e1 := mail.ParseAddress(m.From)
	to, e2 := mail.ParseAddress(v.To)
	if e1 != nil || e2 != nil {
		return ErrDelivery
	}
	dial := tls.Dialer{NetDialer: &net.Dialer{Timeout: 10 * time.Second}, Config: &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host, RootCAs: m.RootCAs}}
	conn, err := dial.DialContext(ctx, "tcp", m.Address)
	if err != nil {
		return ErrDelivery
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if err = conn.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
		return ErrDelivery
	}
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		return ErrDelivery
	}
	defer c.Close()
	if m.Username != "" && c.Auth(smtp.PlainAuth("", m.Username, m.Password, host)) != nil {
		return ErrDelivery
	}
	if c.Mail(from.Address) != nil || c.Rcpt(to.Address) != nil {
		return ErrDelivery
	}
	w, err := c.Data()
	if err != nil {
		return ErrDelivery
	}
	_, err = fmt.Fprintf(w, "From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n", from.String(), to.String(), mime.QEncoding.Encode("utf-8", v.Subject))
	data := base64.StdEncoding.EncodeToString([]byte(v.Body))
	for len(data) > 0 && err == nil {
		n := min(len(data), 76)
		_, err = fmt.Fprintf(w, "%s\r\n", data[:n])
		data = data[n:]
	}
	if err != nil || w.Close() != nil {
		return ErrDelivery
	}
	_ = c.Quit()
	return nil
}
