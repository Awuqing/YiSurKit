package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"os"
	"path/filepath"

	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func (m *tenantManager) logical(ctx context.Context, db *sql.DB, dir string, restore bool) error {
	layout, err := recordTables(ctx, db)
	if err != nil {
		return err
	}
	file := filepath.Join(dir, "records.kit")
	if restore {
		f, err := os.Open(file)
		if err != nil {
			return err
		}
		defer f.Close()
		dec := json.NewDecoder(f)
		var old []recordTable
		if err = dec.Decode(&old); err != nil || encoded(layout) != encoded(old) {
			return fail(409, "schema_changed", "备份与恢复库的表结构不一致")
		}
		return storage.Write(ctx, db, func(tx *sql.Tx) error {
			if err := clearInitialRows(ctx, tx, layout); err != nil {
				return err
			}
			for _, t := range layout {
				if err := importRows(ctx, tx, t, dec, nil); err != nil {
					return err
				}
			}
			if err := dec.Decode(new(any)); err != io.EOF {
				return badCopy
			}
			return nil
		})
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	if err = enc.Encode(layout); err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, t := range layout {
		if err := exportRows(ctx, tx, t, enc); err != nil {
			return err
		}
	}
	return f.Sync()
}
