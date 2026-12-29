package oxs

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"io"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/blob"
	"github.com/xuri/excelize/v2"
)

const previewBytes = 256 << 10

var slideXML = regexp.MustCompile(`^ppt/slides/slide([1-9][0-9]{0,4})\.xml$`)

// OfficeText 只提取可读文本，不执行公式、脚本或嵌入对象，不请求外部文档服务。
func OfficeText(name string, b []byte) ([]byte, error) {
	if len(b) > blob.MaxBytes {
		return nil, ErrContent
	}
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil || len(z.File) > 2048 {
		return nil, ErrContent
	}
	ext := strings.ToLower(filepath.Ext(name))
	parts := map[int]*zip.File{}
	var seq []int
	size := uint64(0)
	for _, f := range z.File {
		if f.UncompressedSize64 > 16<<20 {
			return nil, ErrContent
		}
		size += f.UncompressedSize64
		if size > 32<<20 {
			return nil, ErrContent
		}
		i := 0
		if ext == ".docx" && f.Name == "word/document.xml" {
			i = 1
		}
		if ext == ".pptx" {
			if m := slideXML.FindStringSubmatch(f.Name); m != nil {
				i, _ = strconv.Atoi(m[1])
			}
		}
		if i != 0 {
			if parts[i] != nil {
				return nil, ErrContent
			}
			parts[i] = f
			seq = append(seq, i)
		}
	}
	if ext == ".xlsx" {
		return sheetText(b)
	}
	if len(seq) == 0 {
		return nil, ErrContent
	}
	sort.Ints(seq)
	var dst bytes.Buffer
	for _, i := range seq {
		f, err := parts[i].Open()
		if err != nil {
			return nil, ErrContent
		}
		err = officeXML(f, &dst)
		f.Close()
		if err != nil {
			return nil, ErrContent
		}
		if dst.Len() >= previewBytes {
			break
		}
		dst.WriteByte('\n')
	}
	return dst.Bytes(), nil
}
func officeXML(r io.Reader, dst *bytes.Buffer) error {
	d := xml.NewDecoder(io.LimitReader(r, 16<<20))
	text := false
	depth := 0
	for dst.Len() < previewBytes {
		token, err := d.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		switch v := token.(type) {
		case xml.StartElement:
			depth++
			if depth > 128 {
				return ErrContent
			}
			switch v.Name.Local {
			case "t":
				text = true
			case "tab":
				dst.WriteByte('\t')
			case "br":
				dst.WriteByte('\n')
			}
		case xml.EndElement:
			depth--
			if v.Name.Local == "t" {
				text = false
			}
			if v.Name.Local == "p" {
				dst.WriteByte('\n')
			}
		case xml.CharData:
			if text {
				dst.Write(v[:min(len(v), previewBytes-dst.Len())])
			}
		}
	}
	return nil
}
func sheetText(b []byte) ([]byte, error) {
	file, err := excelize.OpenReader(bytes.NewReader(b), excelize.Options{UnzipSizeLimit: 32 << 20, UnzipXMLSizeLimit: 16 << 20, RawCellValue: true})
	if err != nil {
		return nil, ErrContent
	}
	defer file.Close()
	rows, err := file.Rows(file.GetSheetName(0))
	if err != nil {
		return nil, ErrContent
	}
	defer rows.Close()
	var dst bytes.Buffer
	for n := 0; n < 500 && dst.Len() < previewBytes && rows.Next(); n++ {
		cells, e := rows.Columns(excelize.Options{RawCellValue: true})
		if e != nil {
			return nil, ErrContent
		}
		for _, cell := range cells[:min(64, len(cells))] {
			dst.WriteString(cell[:min(len(cell), previewBytes-dst.Len())])
			if dst.Len() == previewBytes {
				break
			}
			dst.WriteByte('\t')
		}
		dst.WriteByte('\n')
	}
	if rows.Error() != nil {
		return nil, ErrContent
	}
	return dst.Bytes(), nil
}
