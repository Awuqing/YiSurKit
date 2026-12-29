package codegen

import (
	"context"
	"database/sql"
	"errors"
)

// ReportScope 由宿主按本次读取权限确定，报表作者不能指定其他账号或范围。
type ReportScope struct{ UserID, Unit, Scope string }

// ReportReader 是已注册模块显式提供的后台只读能力。定制过查询规则的模块可替换或移除它。
type ReportReader func(context.Context, *sql.DB, Spec, ReportScope, int, func(map[string]any) error) error

var ErrReportLimit = errors.New("报表来源记录过多")

// ScanReport 与标准模块的列表共用表结构、数据范围和类型校验。只读取当前生效的记录。
func ScanReport(ctx context.Context, db *sql.DB, spec Spec, scope ReportScope, limit int, visit func(map[string]any) error) error {
	if db == nil || limit < 1 || visit == nil {
		return badInput
	}
	h, _, err := openResource(db, spec)
	if err != nil {
		return err
	}
	a, err := h.readScope(scope.UserID, scope.Unit, scope.Scope)
	if err != nil {
		return err
	}
	q := h.dialect.Bind(h.selectRows + " WHERE " + a.where + " ORDER BY id DESC LIMIT ?")
	rows, err := db.QueryContext(ctx, q, append(a.args, limit+1)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		count++
		if count > limit {
			return ErrReportLimit
		}
		record, err := h.scan(rows)
		if err != nil {
			return err
		}
		item := map[string]any{"id": record["id"]}
		for _, col := range h.columns {
			if !col.Hidden {
				item[col.API] = record[col.API]
			}
		}
		if err = visit(item); err != nil {
			return err
		}
	}
	return rows.Err()
}
