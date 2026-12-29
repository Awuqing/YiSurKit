package sqlsource

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	ds "github.com/Awuqing/YiSurKit/server/pkg/datasources"
)

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

func (d dialect) query(in ds.Selection, fields []string) (string, []any, error) {
	if !namePattern.MatchString(in.Table) || len(in.Columns) == 0 || len(in.Columns) > 25 || in.Limit < 1 || in.Limit > 2001 || in.Offset < 0 || in.Offset > 10000 {
		return "", nil, ds.ErrInput
	}
	var columns, filters []string
	var args []any
	bind := func(v any) string {
		args = append(args, v)
		i := strconv.Itoa(len(args))
		switch d.key {
		case "sqlserver":
			return "@p" + i
		case "oracle":
			return ":" + i
		case "kingbase":
			return "$" + i
		}
		return "?"
	}
	text := func(key string) string {
		field := "t." + d.quote(key)
		switch d.key {
		case "sqlserver":
			return "CONVERT(nvarchar(max)," + field + ",126)"
		case "kingbase":
			return "CAST(" + field + " AS text)"
		default:
			return "TO_CHAR(" + field + ")"
		}
	}
	for _, key := range in.Columns {
		if !namePattern.MatchString(key) || !slices.Contains(fields, key) {
			return "", nil, ds.ErrSchema
		}
		f := "SUBSTR"
		if d.key == "sqlserver" {
			f = "SUBSTRING"
		}
		columns = append(columns, f+"("+text(key)+",1,4097)")
	}
	for _, v := range in.Where {
		if !namePattern.MatchString(v.Key) || !slices.Contains(fields, v.Key) {
			return "", nil, ds.ErrSchema
		}
		left, right := text(v.Key), bind(v.Value)
		switch d.key {
		case "kingbase":
			left += ` COLLATE "C"`
		case "sqlserver":
			left = "CONVERT(varbinary(max)," + left + ")"
			right = "CONVERT(varbinary(max),CONVERT(nvarchar(max)," + right + "))"
		}
		filters = append(filters, left+"="+right)
	}
	table := d.quote(in.Table)
	if d.key == "sqlserver" {
		table = "[dbo]." + table
	}
	q := "SELECT " + strings.Join(columns, ",") + " FROM " + table + " t"
	if len(filters) > 0 {
		q += " WHERE " + strings.Join(filters, " AND ")
	}
	q += " ORDER BY " + strings.Join(columns, ",")
	if d.key == "sqlserver" || d.key == "oracle" {
		q += " OFFSET " + bind(in.Offset) + " ROWS FETCH NEXT " + bind(in.Limit) + " ROWS ONLY"
	} else {
		q += " LIMIT " + bind(in.Limit) + " OFFSET " + bind(in.Offset)
	}
	return q, args, nil
}
