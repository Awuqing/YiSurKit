package exchange

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/xuri/excelize/v2"
)

func TestFormats(t *testing.T) {
	for _, format := range []string{"csv", "json", "xlsx"} {
		t.Run(format, func(t *testing.T) {
			header := []string{"编号", "名称", "备注"}
			original := []string{"00123", "示例,第一列", "=1+1"}
			var dst bytes.Buffer
			err := Write(&dst, format, header, func(emit func([]string) error) error { return emit(original) })
			if err != nil {
				t.Fatal(err)
			}
			if format == "csv" && !strings.Contains(dst.String(), "'=1+1") {
				t.Fatal("表格公式未转义")
			}
			result, e := Read(format, dst.Bytes(), func(row Row) error {
				if row.Number != 2 || !slices.Equal(row.Values, original) {
					t.Fatalf("值或列顺序变化 %+v", row)
				}
				return nil
			})
			if e != nil || result.Rows != 1 || !slices.Equal(result.Headers, header) {
				t.Fatalf("%v %+v", e, result)
			}
		})
	}
}
func TestRejectUnsafeDocuments(t *testing.T) {
	f := excelize.NewFile()
	defer f.Close()
	if e := f.SetCellValue("Sheet1", "A1", "名称"); e != nil {
		t.Fatal(e)
	}
	if e := f.SetCellFormula("Sheet1", "A2", "=1+2"); e != nil {
		t.Fatal(e)
	}
	b, e := f.WriteToBuffer()
	if e != nil {
		t.Fatal(e)
	}
	if _, e = Read("xlsx", b.Bytes(), nil); e == nil {
		t.Fatal("含公式的工作簿被接收")
	}
	for _, data := range []string{`[{"name":"A","name":"B"}]`, `[{"n":"a"},{"other":1}]`, `[{"n":{}}]`, `[{"n":1}] {}`} {
		if _, e = Read("json", []byte(data), nil); e == nil {
			t.Fatal("接受无效 JSON 表格")
		}
	}
	if _, e = Read("csv", []byte("id,id\n1,2"), nil); e == nil {
		t.Fatal("重复标题")
	}
	if _, e = Read("csv", []byte("title\n"+strings.Repeat("a", 513)), nil); e == nil {
		t.Fatal("超长单元格")
	}
	if e = Validate("users", []p.ExchangeColumn{{Key: "phone_key", Header: "key"}}, nil, false); e == nil {
		t.Fatal("未阻止非公开列")
	}
	if Convert("12345678901", "phone") != "123****8901" || Convert("demo@example.test", "email") != "d***@example.test" || Convert("123456789", "identifier") != "12******89" {
		t.Fatal("脱敏不符")
	}
}
