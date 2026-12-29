package codegen

import (
	"context"
	"database/sql"
	"slices"

	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// TableIndex 仅描述键列顺序及唯一性。表达式、索引名、筛选条件和 SQL 不进入生成器。
type TableIndex struct {
	Fields []string `json:"fields"`
	Unique bool     `json:"unique"`
}

func tableIndexes(ctx context.Context, db *sql.DB, d storage.Dialect, t Table) ([]TableIndex, error) {
	const maxKeys = 2048
	const maxIndexes = 128
	query := map[storage.Dialect]string{
		storage.SQLite: `SELECT i.name,i."unique",COALESCE(c.name,'')
 FROM pragma_index_list(?1,'main') i JOIN pragma_index_info(i.name,'main') c
 WHERE i.origin<>'pk' AND i.partial=0 ORDER BY i.name,c.seqno LIMIT 2049`,
		storage.MySQL: `SELECT index_name,non_unique=0,CASE WHEN sub_part IS NULL THEN COALESCE(column_name,'') ELSE '' END
 FROM information_schema.statistics
 WHERE table_schema=DATABASE() AND CAST(table_name AS BINARY)=CAST(? AS BINARY)
 AND index_name<>'PRIMARY' AND index_type='BTREE' ORDER BY index_name,seq_in_index LIMIT 2049`,
		storage.PostgreSQL: `SELECT i.indexrelid::text,i.indisunique,COALESCE(a.attname,'')
 FROM pg_catalog.pg_index i JOIN pg_catalog.pg_class t ON t.oid=i.indrelid
 JOIN LATERAL unnest(i.indkey) WITH ORDINALITY AS k(num,pos) ON k.pos<=i.indnkeyatts
 LEFT JOIN pg_catalog.pg_attribute a ON a.attrelid=t.oid AND a.attnum=k.num
 WHERE t.relnamespace=current_schema()::regnamespace AND t.relname=$1 AND i.indisvalid
 AND NOT i.indisprimary AND i.indpred IS NULL AND i.indexprs IS NULL
 ORDER BY i.indexrelid,k.pos LIMIT 2049`,
	}[d]
	rows, e := db.QueryContext(ctx, query, t.Name)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []TableIndex
	var current TableIndex
	var name string
	skip := false
	emit := func() {
		if !skip && len(current.Fields) > 0 && len(out) < maxIndexes {
			out = append(out, current)
		}
	}
	for n := 1; rows.Next(); n++ {
		var key, field string
		var unique bool
		if e := rows.Scan(&key, &unique, &field); e != nil {
			return nil, e
		}
		if key != name {
			emit()
			if len(out) == maxIndexes {
				return out, nil
			}
			current = TableIndex{Unique: unique}
			name = key
			skip = false
		}
		// 仅展示完整的普通列索引，不能把超限、表达式或保留字段误报为单列约束。
		if n > maxKeys {
			return out, nil
		}
		if field != "id" && !slices.ContainsFunc(t.Spec.Fields, func(f Field) bool { return f.Name == field }) {
			skip = true
		}
		current.Fields = append(current.Fields, field)
	}
	if e := rows.Err(); e != nil {
		return nil, e
	}
	emit()
	return out, nil
}
