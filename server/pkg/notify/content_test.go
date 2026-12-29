package notify

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"
)

func TestMailAttachment(t *testing.T) {
	var buf bytes.Buffer
	user := mail.Address{Address: "recipient@example.test"}
	file := &Attachment{Name: "示例报告.pdf", Data: bytes.Repeat([]byte("abc"), 500)}
	v := Message{Subject: "测试", Body: "<unsafe>\n第二行", HTML: true, Attachment: file}
	if err := writeMail(&buf, &user, &user, v); err != nil {
		t.Fatal(err)
	}
	msg, err := mail.ReadMessage(&buf)
	if err != nil {
		t.Fatal(err)
	}
	med, args, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil || med != "multipart/mixed" {
		t.Fatal("附件邮件格式错误")
	}
	r := multipart.NewReader(msg.Body, args["boundary"])
	for i := 0; i < 2; i++ {
		part, err := r.NextPart()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, part))
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 && !strings.Contains(string(data), "&lt;unsafe&gt;<br>第二行") {
			t.Fatal("HTML 应转义并保留换行")
		}
		if i == 1 && (part.FileName() != file.Name || !bytes.Equal(data, file.Data)) {
			t.Fatal("附件文件名或内容不一致")
		}
	}
	file.Name = "untrusted\r\nname"
	if writeMail(io.Discard, &user, &user, v) == nil {
		t.Fatal("非法附件名未拒绝")
	}
}
