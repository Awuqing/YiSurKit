package oxs

import (
	"archive/zip"
	"bytes"
	"github.com/xuri/excelize/v2"
	"strings"
	"testing"
)

func TestOfficeText(t *testing.T) {
	for _, tc := range []struct{ name, entry string }{{"a.docx", "word/document.xml"}, {"slides.pptx", "ppt/slides/slide1.xml"}} {
		var buf bytes.Buffer
		z := zip.NewWriter(&buf)
		w, e := z.Create(tc.entry)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = w.Write([]byte(`<root><p><t>正文</t></p><data>隐藏</data></root>`)); e != nil {
			t.Fatal(e)
		}
		if e = z.Close(); e != nil {
			t.Fatal(e)
		}
		out, e := OfficeText(tc.name, buf.Bytes())
		if e != nil || strings.TrimSpace(string(out)) != "正文" {
			t.Fatal(tc.name, e)
		}
	}
	f := excelize.NewFile()
	defer f.Close()
	if e := f.SetCellValue("Sheet1", "A1", "业务单号"); e != nil {
		t.Fatal(e)
	}
	buf, e := f.WriteToBuffer()
	if e != nil {
		t.Fatal(e)
	}
	out, e := OfficeText("data.xlsx", buf.Bytes())
	if e != nil || strings.TrimSpace(string(out)) != "业务单号" {
		t.Fatal(e)
	}
	if _, e = OfficeText("a.docx", buf.Bytes()); e == nil {
		t.Fatal("格式未核对")
	}
	if _, e = OfficeText("a.pptx", []byte("invalid")); e == nil {
		t.Fatal("错误格式被接收")
	}
}
