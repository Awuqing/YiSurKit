package exchange

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/xuri/excelize/v2"
)

type Row struct {
	Number int
	Values []string
}

// Read 按逻辑行读取。第一行固定为标题，错误报告和重试沿用同一行号。
func Read(format string, data []byte, visit func(Row) error) (p.ExchangeHeaders, error) {
	var out p.ExchangeHeaders
	if len(data) == 0 || len(data) > MaxInput {
		return out, ErrLimit
	}
	if format != "xlsx" {
		data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
		if !utf8.Valid(data) {
			return out, ErrFormat
		}
	}
	emit := func(n int, cells []string) error {
		if len(cells) > MaxColumns || n > MaxRows+1 {
			return ErrLimit
		}
		if n == 1 {
			seen := map[string]bool{}
			for _, h := range cells {
				if !Header(h) || seen[h] {
					return ErrFields
				}
				out.Headers = append(out.Headers, h)
				seen[h] = true
			}
			if len(seen) == 0 {
				return ErrFields
			}
			return nil
		}
		if len(cells) > len(out.Headers) {
			return ErrFields
		}
		values := make([]string, len(out.Headers))
		has := false
		for i, v := range cells {
			if !plain(v, 512) {
				return ErrLimit
			}
			v = strings.TrimSpace(v)
			if format == "csv" && strings.HasPrefix(v, "'") && dangerous(v[1:]) {
				v = v[1:]
			}
			if v != "" {
				has = true
			}
			values[i] = v
		}
		if !has {
			return nil
		}
		out.Rows++
		if visit != nil {
			return visit(Row{n, values})
		}
		return nil
	}
	var err error
	switch format {
	case "csv":
		r := csv.NewReader(bytes.NewReader(data))
		r.FieldsPerRecord = -1
		for i := 1; ; i++ {
			cells, e := r.Read()
			if e == io.EOF {
				break
			}
			if e != nil {
				return out, ErrFormat
			}
			if err = emit(i, cells); err != nil {
				break
			}
		}
	case "xlsx":
		err = readWorkbook(data, emit)
	case "json":
		err = readJSON(data, emit)
	default:
		err = ErrFormat
	}
	if err == nil && len(out.Headers) == 0 {
		err = ErrFields
	}
	return out, err
}

func readJSON(data []byte, emit func(int, []string) error) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	opening, e := d.Token()
	if e != nil || opening != json.Delim('[') {
		return ErrFormat
	}
	var headers []string
	for row := 2; d.More(); row++ {
		t, e := d.Token()
		if e != nil || t != json.Delim('{') {
			return ErrFormat
		}
		values := map[string]string{}
		for d.More() {
			k, e := d.Token()
			name, ok := k.(string)
			if !ok || e != nil {
				return ErrFormat
			}
			if _, dup := values[name]; dup || len(values) >= MaxColumns {
				return ErrFields
			}
			if row == 2 {
				headers = append(headers, name)
			}
			t, e = d.Token()
			if e != nil {
				return ErrFormat
			}
			var v string
			switch value := t.(type) {
			case string:
				v = value
			case nil:
			case bool:
				v = strconv.FormatBool(value)
			case json.Number:
				v = value.String()
			default:
				return ErrFormat
			}
			values[name] = v
		}
		if _, e = d.Token(); e != nil {
			return ErrFormat
		}
		if row == 2 {
			if e = emit(1, headers); e != nil {
				return e
			}
		}
		cells := make([]string, len(headers))
		for i, h := range headers {
			cells[i] = values[h]
			delete(values, h)
		}
		if len(values) > 0 {
			return ErrFields
		}
		if e = emit(row, cells); e != nil {
			return e
		}
	}
	if t, e := d.Token(); e != nil || t != json.Delim(']') {
		return ErrFormat
	}
	if _, e := d.Token(); e != io.EOF {
		return ErrFormat
	}
	return nil
}

func readWorkbook(data []byte, emit func(int, []string) error) error {
	z, e := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if e != nil || len(z.File) > 512 {
		return ErrFormat
	}
	var total uint64
	for _, file := range z.File {
		if file.UncompressedSize64 > 32<<20 {
			return ErrLimit
		}
		total += file.UncompressedSize64
		if total > 48<<20 {
			return ErrLimit
		}
		if strings.HasSuffix(file.Name, ".bin") || strings.HasPrefix(file.Name, "xl/externalLinks/") {
			return ErrFormat
		}
		if strings.HasPrefix(file.Name, "xl/worksheets/") && strings.HasSuffix(file.Name, ".xml") {
			r, err := file.Open()
			if err != nil {
				return ErrFormat
			}
			err = checkWorksheet(r)
			r.Close()
			if err != nil {
				return err
			}
		}
	}
	f, e := excelize.OpenReader(bytes.NewReader(data), excelize.Options{UnzipSizeLimit: 48 << 20, UnzipXMLSizeLimit: 32 << 20, RawCellValue: true})
	if e != nil {
		return ErrFormat
	}
	defer f.Close()
	if len(f.GetSheetList()) != 1 {
		return ErrFormat
	}
	rows, e := f.Rows(f.GetSheetName(0))
	if e != nil {
		return ErrFormat
	}
	defer rows.Close()
	for i := 1; rows.Next(); i++ {
		v, e := rows.Columns(excelize.Options{RawCellValue: true})
		if e != nil {
			return ErrFormat
		}
		if e = emit(i, v); e != nil {
			return e
		}
	}
	if rows.Error() != nil {
		return ErrFormat
	}
	return nil
}
func checkWorksheet(r io.Reader) error {
	d := xml.NewDecoder(io.LimitReader(r, 32<<20))
	for {
		t, err := d.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return ErrFormat
		}
		if cell, ok := t.(xml.StartElement); ok {
			switch cell.Name.Local {
			case "f":
				return ErrFormat
			case "c":
				for _, a := range cell.Attr {
					if a.Name.Local == "r" {
						col, row, e := excelize.CellNameToCoordinates(a.Value)
						if e != nil || col > MaxColumns || row > MaxRows+1 {
							return ErrLimit
						}
					}
				}
			}
		}
	}
}
