package notify

import (
	"encoding/base64"
	"fmt"
	"html"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"net/textproto"
	"strings"
)

// ErrUnknown 表示渠道可能已接受请求，需要先核对回执，禁止自动重复投递。
var ErrUnknown = fmt.Errorf("%w，渠道结果未知", ErrDelivery)

type Attachment struct {
	Name string `json:"name"`
	Data []byte `json:"data"`
}

// SMSRoute 由服务端选取中继使用的供应商签名及已审核模板。变量顺序与发布版本一致。
type SMSRoute struct {
	Vendor     string   `json:"vendor"`
	Signature  string   `json:"signature"`
	Template   string   `json:"template"`
	Parameters []string `json:"parameters,omitempty"`
}

func writeMail(w io.Writer, from, to *mail.Address, v Message) error {
	if _, err := fmt.Fprintf(w, "From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\n", from.String(), to.String(), mime.QEncoding.Encode("utf-8", v.Subject)); err != nil {
		return err
	}
	typ := "text/plain; charset=utf-8"
	body := v.Body
	if v.HTML {
		typ = "text/html; charset=utf-8"
		body = "<html><body><p>" + strings.ReplaceAll(html.EscapeString(body), "\n", "<br>") + "</p></body></html>"
	}
	if v.Attachment == nil {
		if _, err := fmt.Fprintf(w, "Content-Type: %s\r\nContent-Transfer-Encoding: base64\r\n\r\n", typ); err != nil {
			return err
		}
		return writeBase64(w, []byte(body))
	}
	a := v.Attachment
	if a.Name == "" || strings.ContainsAny(a.Name, "\r\n\x00/\\") || len(a.Data) > 2<<20 {
		return ErrDelivery
	}
	writer := multipart.NewWriter(w)
	if _, err := fmt.Fprintf(w, "Content-Type: multipart/mixed; boundary=\"%s\"\r\n\r\n", writer.Boundary()); err != nil {
		return err
	}
	part, err := writer.CreatePart(textproto.MIMEHeader{"Content-Type": {typ}, "Content-Transfer-Encoding": {"base64"}})
	if err != nil {
		return err
	}
	if err = writeBase64(part, []byte(body)); err != nil {
		return err
	}
	part, err = writer.CreatePart(textproto.MIMEHeader{"Content-Type": {"application/octet-stream"}, "Content-Disposition": {mime.FormatMediaType("attachment", map[string]string{"filename": a.Name})}, "Content-Transfer-Encoding": {"base64"}})
	if err != nil {
		return err
	}
	if err = writeBase64(part, a.Data); err != nil {
		return err
	}
	return writer.Close()
}
func writeBase64(w io.Writer, b []byte) error {
	for len(b) > 0 {
		n := min(len(b), 57)
		if _, err := io.WriteString(w, base64.StdEncoding.EncodeToString(b[:n])+"\r\n"); err != nil {
			return err
		}
		b = b[n:]
	}
	return nil
}
