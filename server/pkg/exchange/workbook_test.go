package exchange

import (
	"bytes"
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

func TestWriteWorkbookValues(t *testing.T) {
	at := time.Date(2041, 2, 1, 0, 1, 2, 0, time.FixedZone("UTC+8", 8*3600))
	sheets := []Worksheet{
		{Name: "交易", Headers: []string{"客户", "业务编号", "金额", "时间"}, Decimals: []int{2}, Scale: 2,
			Rows: [][]any{{"=1+2", "000123", int64(-1), at}, {"+123", int64(math.MaxInt64), int64(math.MinInt64), nil}}},
		{Name: "Usage", Headers: []string{"Name", "CNY"}, Decimals: []int{1}, Scale: 6,
			Rows: [][]any{{"@sample", int64(1)}, {"-02", int64(35000)}}},
	}
	var buf bytes.Buffer
	if err := WriteWorkbook(context.Background(), &buf, sheets); err != nil {
		t.Fatal(err)
	}
	book, err := excelize.OpenReader(&buf)
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	if names := book.GetSheetList(); !slices.Equal(names, []string{"交易", "Usage"}) {
		t.Fatal("工作表或顺序错误", names)
	}
	for sheet, cells := range map[string]map[string]string{
		"交易": {"A2": "=1+2", "B2": "000123", "C2": "-0.01", "D2": "2041-02-01 00:01:02",
			"A3": "+123", "B3": "9223372036854775807", "C3": "-92233720368547758.08", "D3": ""},
		"Usage": {"A2": "@sample", "B2": "0.000001", "A3": "-02", "B3": "0.035000"},
	} {
		for cell, want := range cells {
			got, err := book.GetCellValue(sheet, cell)
			formula, formulaErr := book.GetCellFormula(sheet, cell)
			if err != nil || formulaErr != nil || formula != "" || got != want {
				t.Fatalf("%s %s 得到 %q，预期 %q，公式 %q，错误 %v %v", sheet, cell, got, want, formula, err, formulaErr)
			}
		}
	}
}

func TestWriteWorkbookRejectsPartialOutput(t *testing.T) {
	valid := Worksheet{Name: "Data", Headers: []string{"ID"}, Rows: [][]any{{"001"}}}
	for _, tc := range []struct {
		next Worksheet
		want error
	}{
		{Worksheet{Name: "DATA", Headers: valid.Headers}, ErrFields},
		{Worksheet{Name: "Bad", Headers: valid.Headers, Decimals: []int{1}, Scale: 2}, ErrFields},
		{Worksheet{Name: "Bad", Headers: valid.Headers, Rows: [][]any{{"1", "2"}}}, ErrFields},
		{Worksheet{Name: "Bad", Headers: valid.Headers, Rows: [][]any{{1.23}}}, ErrFields},
		{Worksheet{Name: "Bad", Headers: valid.Headers, Rows: [][]any{{strings.Repeat("字", 32768)}}}, ErrLimit},
	} {
		var buf bytes.Buffer
		if err := WriteWorkbook(context.Background(), &buf, []Worksheet{valid, tc.next}); !errors.Is(err, tc.want) || buf.Len() != 0 {
			t.Fatalf("错误的第二张表不应留下可下载内容，实际字节 %d，错误 %v", buf.Len(), err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var buf bytes.Buffer
	if err := WriteWorkbook(ctx, &buf, []Worksheet{valid}); !errors.Is(err, context.Canceled) || buf.Len() != 0 {
		t.Fatal("已取消的请求不应生成文件", err)
	}
}
