package exchange

import (
	"context"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"
)

// Worksheet 是需要保留数字精度、格式或多工作表的报表。列号从 0 开始。
// 仅接受 nil、string、int64 和 time.Time。Decimals 指定按同一小数位数缩放的整数列。
// time.Time 沿用调用方选定的时区，输出年月日和时分秒。
type Worksheet struct {
	Name     string
	Headers  []string
	Widths   map[int]float64
	Decimals []int
	Scale    int
	Rows     [][]any
}

// WriteWorkbook 生成带筛选、冻结表头的工作簿。单表纯文本大批量导出仍可用流式 Write。
func WriteWorkbook(ctx context.Context, dst io.Writer, sheets []Worksheet) error {
	if len(sheets) == 0 || len(sheets) > 64 {
		return ErrFields
	}
	seen := map[string]bool{}
	total := 0
	for _, sheet := range sheets {
		name := strings.ToLower(sheet.Name)
		if name == "" || seen[name] || strings.TrimSpace(name) != name || strings.ContainsAny(name, "\\/?*[]:") || utf8.RuneCountInString(name) > 31 {
			return ErrFields
		}
		seen[name] = true
		total += len(sheet.Rows)
		if total > MaxExport {
			return ErrLimit
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	f := excelize.NewFile()
	defer f.Close()
	for i, s := range sheets {
		if i == 0 {
			if err := f.SetSheetName("Sheet1", s.Name); err != nil {
				return err
			}
		} else if _, err := f.NewSheet(s.Name); err != nil {
			return err
		}
		if err := writeSheet(ctx, f, s); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return f.Write(dst)
}

func writeSheet(ctx context.Context, f *excelize.File, p Worksheet) error {
	name, rows := p.Name, p.Rows
	if len(p.Headers) == 0 || len(p.Headers) > 36 || p.Scale < 0 || p.Scale > 15 || len(p.Decimals) > 0 && p.Scale == 0 {
		return ErrFields
	}
	for _, index := range p.Decimals {
		if index < 0 || index >= len(p.Headers) {
			return ErrFields
		}
	}
	header, err := f.NewStyle(&excelize.Style{Font: &excelize.Font{Color: "FFFFFF"}, Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"0052D9"}},
		Alignment: &excelize.Alignment{Vertical: "center"}})
	if err != nil {
		return err
	}
	last := strconv.Itoa(len(rows) + 1)
	for i, text := range p.Headers {
		if !Header(text) {
			return ErrFields
		}
		col, err := excelize.ColumnNumberToName(i + 1)
		if err != nil {
			return err
		}
		if err = f.SetCellStr(name, col+"1", text); err != nil {
			return err
		}
		width := float64(18)
		if w := p.Widths[i]; w > 0 {
			width = w
		}
		if err = f.SetColWidth(name, col, col, width); err != nil {
			return err
		}
	}
	right, err := excelize.ColumnNumberToName(len(p.Headers))
	if err != nil {
		return err
	}
	if err = f.SetCellStyle(name, "A1", right+"1", header); err != nil {
		return err
	}
	if err = f.SetRowHeight(name, 1, 24); err != nil {
		return err
	}
	if err = f.SetPanes(name, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"}); err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	if err = f.AutoFilter(name, "A1:"+right+last, nil); err != nil {
		return err
	}
	if p.Scale > 0 {
		format := "#,##0." + strings.Repeat("0", p.Scale)
		money, err := f.NewStyle(&excelize.Style{CustomNumFmt: &format})
		if err != nil {
			return err
		}
		for _, i := range p.Decimals {
			col, err := excelize.ColumnNumberToName(i + 1)
			if err != nil {
				return err
			}
			if err = f.SetCellStyle(name, col+"2", col+last, money); err != nil {
				return err
			}
		}
	}
	for index, row := range rows {
		if err = ctx.Err(); err != nil {
			return err
		}
		if len(row) != len(p.Headers) {
			return ErrFields
		}
		for i, value := range row {
			cell, err := excelize.CoordinatesToCellName(i+1, index+2)
			if err != nil {
				return err
			}
			switch v := value.(type) {
			case nil:
				continue
			case string:
				// 所有外部文本均写入文本单元格。即使以 =、+、- 或 @ 开头，也不创建公式或外链。
				if utf8.RuneCountInString(v) > 32767 || !utf8.ValidString(v) {
					return ErrLimit
				}
				err = f.SetCellStr(name, cell, v)
			case time.Time:
				err = f.SetCellStr(name, cell, v.Format(time.DateTime))
			case int64:
				switch {
				case slices.Contains(p.Decimals, i):
					err = writeScaled(f, name, cell, v, p.Scale)
				case v > 999999999999999 || v < -999999999999999:
					err = f.SetCellStr(name, cell, strconv.FormatInt(v, 10))
				default:
					err = f.SetCellInt(name, cell, v)
				}
			default:
				return ErrFields
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// 不经过浮点乘除。超出 Excel 十五位有效数字的金额按原值文本保留，防止打开时发生取整。
func writeScaled(f *excelize.File, sheet, cell string, amount int64, scale int) error {
	digits := strings.TrimPrefix(strconv.FormatInt(amount, 10), "-")
	digits = strings.Repeat("0", max(0, scale+1-len(digits))) + digits
	pos := len(digits) - scale
	text := digits[:pos] + "." + digits[pos:]
	if amount < 0 {
		text = "-" + text
	}
	if len(digits) > 15 {
		return f.SetCellStr(sheet, cell, text)
	}
	return f.SetCellDefault(sheet, cell, text)
}
