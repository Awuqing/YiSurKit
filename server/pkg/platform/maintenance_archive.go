package platform

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"maps"
	"slices"

	"github.com/Awuqing/YiSurKit/server/pkg/blob"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/maintenance"
	"github.com/Awuqing/YiSurKit/server/pkg/oxs"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// 清单和记录与文件内容在同一加密流中。记录只含列名和数据，不包含可运行的 SQL。
type backupManifest struct {
	Format        int
	Driver        storage.Dialect
	Local         bool
	Modules       []string
	Site          string
	MigrationHash string
	Layout        []recordTable
	Files         int
	Records       int64
	FileBytes     int64
}
type backupObject struct {
	ID     string
	Size   int64
	Digest string
	Parts  int
}
type drillTarget struct {
	tx     *sql.Tx
	files  blob.Store
	layout []recordTable
	oxs    bool
}

func migrationHash(ctx context.Context, db reader) (string, error) {
	rows, err := db.QueryContext(ctx, "SELECT module,version,digest FROM kit_migrations ORDER BY module,version")
	if err != nil {
		return "", err
	}
	defer rows.Close()
	h := sha256.New()
	enc := json.NewEncoder(h)
	for rows.Next() {
		var module string
		var version int
		var hash []byte
		if err = rows.Scan(&module, &version, &hash); err != nil {
			return "", err
		}
		if len(hash) != sha256.Size {
			return "", maintenance.ErrInvalid
		}
		if err = enc.Encode([]any{module, version, hash}); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), rows.Err()
}
func (s *Server) sealBackup(ctx context.Context, id string) (maintenance.Seal, error) {
	return s.maintenance().vault.Create(ctx, id, func(w io.Writer) error {
		d := storage.DialectFor(s.db)
		options := &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead}
		if d == storage.SQLite {
			options.Isolation = sql.LevelDefault
		}
		tx, err := s.db.BeginTx(ctx, options)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		v := backupManifest{Format: 1, Driver: d, Site: identity.MAC(s.auth.Secret, "maintenance/"+id), Local: s.cfg.Local, Modules: slices.Sorted(maps.Keys(s.cfg.active))}
		if v.MigrationHash, err = migrationHash(ctx, tx); err != nil {
			return err
		}
		if v.Layout, err = tableLayout(ctx, tx, d); err != nil {
			return err
		}
		if err = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM kit_files").Scan(&v.Files); err != nil {
			return err
		}
		enc := json.NewEncoder(w)
		if err = enc.Encode(v); err != nil {
			return err
		}
		for _, t := range v.Layout {
			if err = exportRows(ctx, tx, t, enc); err != nil {
				return err
			}
		}
		resolver := oxs.Resolver{Base: s.cfg.Files}
		q := `SELECT id,size,digest,'' FROM kit_files ORDER BY id`
		if x := s.oxs(); x != nil {
			resolver = x.Resolver
			q = `SELECT f.id,f.size,f.digest,COALESCE(m.loc_json,'') FROM kit_files f LEFT JOIN kit_oxs_media m ON m.file_id=f.id ORDER BY f.id`
		}
		rows, err := tx.QueryContext(ctx, q)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var f p.File
			var raw string
			if err = rows.Scan(&f.ID, &f.Size, &f.Digest, &raw); err != nil {
				return err
			}
			loc := oxs.Base(f.ID)
			if raw != "" {
				loc = oxs.Location{}
				if err = json.Unmarshal([]byte(raw), &loc); err != nil {
					return err
				}
			}
			if err = enc.Encode(backupObject{f.ID, f.Size, f.Digest, len(loc.Keys)}); err != nil {
				return err
			}
			// 位置也从同一数据库快照读取。文件被并发迁移或删除时，无法逐片核验就放弃发布。
			if err = resolver.Walk(ctx, loc, f, func(_ int, part []byte) error { return enc.Encode(part) }); err != nil {
				return err
			}
			v.Files--
		}
		if err = rows.Err(); err != nil {
			return err
		}
		if v.Files != 0 {
			return maintenance.ErrInvalid
		}
		return nil
	})
}
func (s *Server) readBackup(ctx context.Context, id string, seal maintenance.Seal, dest *drillTarget) (v backupManifest, err error) {
	err = s.maintenance().vault.Read(ctx, id, seal, func(r io.Reader) error {
		dec := json.NewDecoder(r)
		if e := dec.Decode(&v); e != nil || v.Format != 1 || !slices.Contains([]storage.Dialect{storage.SQLite, storage.MySQL, storage.PostgreSQL}, v.Driver) || len(v.Layout) == 0 || v.Files < 0 || v.Records != 0 || v.FileBytes != 0 {
			return maintenance.ErrInvalid
		}
		if s.db != nil && (v.Driver != storage.DialectFor(s.db) || v.Local != s.cfg.Local || v.Site != identity.MAC(s.auth.Secret, "maintenance/"+id)) {
			return maintenance.ErrInvalid
		}
		var tx *sql.Tx
		if dest != nil {
			tx = dest.tx
			if encoded(v.Layout) != encoded(dest.layout) {
				return maintenance.ErrInvalid
			}
			// SQL 标识符只取自本次独立建库后读取的数据库目录。
			v.Layout = dest.layout
			if e := clearInitialRows(ctx, tx, v.Layout); e != nil {
				return e
			}
		}
		expectedFiles := int64(-1)
		for _, t := range v.Layout {
			var n int64
			if len(t.Columns) == 0 || len(t.Columns) != len(t.DataTypes) {
				return maintenance.ErrInvalid
			}
			if e := importRows(ctx, tx, t, dec, &n); e != nil {
				return e
			}
			if t.Name == "kit_files" {
				expectedFiles = n
			}
			if tx != nil {
				var actual int64
				if e := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM "`+t.Name+`"`).Scan(&actual); e != nil || n != actual {
					return maintenance.ErrInvalid
				}
			}
			v.Records += n
		}
		if expectedFiles != int64(v.Files) {
			return maintenance.ErrInvalid
		}
		for i := 0; i < v.Files; i++ {
			var f backupObject
			if e := dec.Decode(&f); e != nil {
				return maintenance.ErrInvalid
			}
			if e := f.verify(ctx, dec, dest); e != nil {
				return e
			}
			v.FileBytes += f.Size
		}
		if dec.Decode(new(any)) != io.EOF {
			return maintenance.ErrInvalid
		}
		return nil
	})
	return
}
func (f backupObject) verify(ctx context.Context, dec *json.Decoder, dest *drillTarget) error {
	if f.Size < 1 || f.Size > oxs.MaxSize || !oxs.DigestOK(f.Digest) || f.Parts != 1 && f.Parts != oxs.Count(f.Size) || f.Parts == 1 && f.Size > blob.MaxBytes {
		return maintenance.ErrInvalid
	}
	loc := oxs.Base(f.ID)
	loc.Keys = nil
	h := sha256.New()
	for i := 0; i < f.Parts; i++ {
		var data []byte
		size := oxs.Size(f.Size, i)
		if f.Parts == 1 {
			size = int(f.Size)
		}
		if err := dec.Decode(&data); err != nil || len(data) != size {
			return maintenance.ErrInvalid
		}
		h.Write(data)
		if dest != nil {
			key := f.ID
			if i != 0 {
				key = random(20)
			}
			if err := dest.files.Put(ctx, key, data); err != nil {
				return err
			}
			loc.Keys = append(loc.Keys, key)
		}
	}
	if hex.EncodeToString(h.Sum(nil)) != f.Digest {
		return maintenance.ErrInvalid
	}
	if dest == nil {
		return nil
	}
	var ok bool
	if err := dest.tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM kit_files WHERE id=? AND size=? AND digest=?)", f.ID, f.Size, f.Digest).Scan(&ok); err != nil || !ok {
		return maintenance.ErrInvalid
	}
	if dest.oxs {
		r, err := dest.tx.ExecContext(ctx, `UPDATE kit_oxs_media SET node_alias=?,object_key=?,loc_json=? WHERE file_id=?`, oxs.Default, f.ID, encoded(loc), f.ID)
		if err != nil {
			return err
		}
		if n, e := r.RowsAffected(); e != nil || n != 1 && f.Parts > 1 {
			return maintenance.ErrInvalid
		}
	} else if f.Parts != 1 {
		return maintenance.ErrInvalid
	}
	resolver := oxs.Resolver{Base: dest.files}
	return resolver.Walk(ctx, loc, p.File{ID: f.ID, Size: f.Size, Digest: f.Digest}, func(int, []byte) error { return nil })
}
