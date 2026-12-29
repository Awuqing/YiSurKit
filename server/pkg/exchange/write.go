package exchange

import (
	"encoding/csv"
	"encoding/json"
	"io"

	"github.com/xuri/excelize/v2"
)

// Write 各格式均按行构造。Excelize 的流式写入避免为每一行保留工作表单元格。
func Write(dst io.Writer, format string, headers []string, produce func(emit func([]string) error) error) error {
	if len(headers) == 0 || len(headers) > 36 {
		return ErrFields
	}
	for _, header := range headers {
		if !Header(header) {
			return ErrFields
		}
	}
	emit := func(values []string) error { return nil }
	finish := func() error { return nil }
	var err error
	switch format {
	case "csv":
		if _, err = io.WriteString(dst, "\ufeff"); err != nil {
			return err
		}
		out := csv.NewWriter(dst)
		out.UseCRLF = true
		if err = out.Write(headers); err != nil {
			return err
		}
		emit = func(values []string) error {
			// 仅文本表格需要阻止客户端把用户输入解释为公式。
			safe := make([]string, len(values))
			for i, v := range values {
				if dangerous(v) {
					v = "'" + v
				}
				safe[i] = v
			}
			return out.Write(safe)
		}
		finish = func() error { out.Flush(); return out.Error() }
	case "json":
		if _, err = io.WriteString(dst, "["); err != nil {
			return err
		}
		prefix := ""
		emit = func(values []string) error {
			// 保留自定义字段顺序，不使用 map 的键名排序。
			raw := append([]byte(prefix), '{')
			for i, key := range headers {
				if i > 0 {
					raw = append(raw, ',')
				}
				k, _ := json.Marshal(key)
				v, _ := json.Marshal(values[i])
				raw = append(raw, k...)
				raw = append(raw, ':')
				raw = append(raw, v...)
			}
			prefix = ",\n"
			_, e := dst.Write(append(raw, '}'))
			return e
		}
		finish = func() error { _, e := io.WriteString(dst, "]"); return e }
	case "xlsx":
		f := excelize.NewFile()
		defer f.Close()
		out, e := f.NewStreamWriter("Sheet1")
		if e != nil {
			return e
		}
		if e = out.SetColWidth(1, len(headers), 22); e != nil {
			return e
		}
		row := 0
		emit = func(values []string) error {
			row++
			pos, e := excelize.CoordinatesToCellName(1, row)
			if e != nil {
				return e
			}
			line := make([]any, len(values))
			for i, v := range values {
				line[i] = v
			}
			return out.SetRow(pos, line)
		}
		if e = emit(headers); e != nil {
			return e
		}
		finish = func() error {
			if e := out.Flush(); e != nil {
				return e
			}
			return f.Write(dst)
		}
	default:
		return ErrFormat
	}
	count := 0
	if err = produce(func(values []string) error {
		count++
		if count > MaxExport {
			return ErrLimit
		}
		if len(values) != len(headers) {
			return ErrFields
		}
		return emit(values)
	}); err != nil {
		return err
	}
	return finish()
}
