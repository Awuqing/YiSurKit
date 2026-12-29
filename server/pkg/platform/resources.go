package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/Awuqing/YiSurKit/server/pkg/blob"
	"strings"
	"time"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func scanConfig(row scanner) (v p.Config, err error) {
	var value string
	err = row.Scan(&v.Kind, &v.Key, &value, &v.Revision)
	v.Value = json.RawMessage(value)
	return
}
func handleConfigs(c *request, in p.ConfigQuery) (out p.Configs, err error) {
	q := "SELECT * FROM kit_config WHERE 1=1"
	var args []any
	switch in.Kind {
	case "":
	case "settings":
		q += " AND kind IN('parameter','setting')"
	default:
		q += " AND kind=?"
		args = append(args, in.Kind)
	}
	if in.Key != "" {
		q += " AND instr(key,?)>0"
		args = append(args, in.Key)
	}
	out.Items, out.Total, err = page(c, in.Page, q+" ORDER BY kind,key", args, scanConfig)
	return
}
func handleSaveConfig(c *request, in p.ConfigChange) (p.Config, error) {
	key, kind := c.path("key"), c.path("kind")
	return mutate(c, in, kind+"/"+key, func(tx *sql.Tx) (p.Config, error) {
		var zero p.Config
		if !validKey(key) || len(in.Value) > 65536 || !json.Valid(in.Value) || string(in.Value) == "null" {
			return zero, bad("config")
		}
		switch kind {
		case "dictionary":
			var items map[string]string
			if json.Unmarshal(in.Value, &items) != nil || len(items) == 0 {
				return zero, bad("dictionary")
			}
			for k, v := range items {
				if !validKey(k) || !textOK(v, 128) {
					return zero, bad("dictionary")
				}
			}
		case "parameter":
			if in.Value[0] == '[' || in.Value[0] == '{' {
				return zero, bad("parameter")
			}
		case "setting":
		default:
			return zero, bad("kind")
		}
		var r sql.Result
		var err error
		if in.Revision == 0 {
			r, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_config VALUES(?,?,?,1) ON CONFLICT DO NOTHING", kind, key, string(in.Value))
		} else {
			r, err = tx.ExecContext(c.ctx(), "UPDATE kit_config SET value=?,revision=revision+1 WHERE kind=? AND key=? AND revision=?", string(in.Value), kind, key, in.Revision)
		}
		if err != nil {
			return zero, err
		}
		if n, _ := r.RowsAffected(); n != 1 {
			return zero, conflict
		}
		return scanConfig(tx.QueryRowContext(c.ctx(), "SELECT * FROM kit_config WHERE kind=? AND key=?", kind, key))
	})
}
func handleAudit(c *request, in p.AuditQuery) (p.Audits, error) {
	return ListAudits(c.ctx(), c.s.db, c.actor, in)
}

const fileQuery = `SELECT f.id,f.owner,f.name,f.size,f.digest,f.created FROM kit_files f JOIN kit_accounts u ON u.id=f.owner WHERE `

func (c *request) canDeleteFile(owner string) bool {
	return owner == c.session.User.ID || c.session.Role.Key == "admin"
}
func (c *request) scanFile(row scanner) (v p.File, err error) {
	err = row.Scan(&v.ID, &v.OwnerID, &v.Name, &v.Size, &v.Digest, &v.CreatedAt)
	v.CanDelete = c.canDeleteFile(v.OwnerID)
	return
}
func handleFiles(c *request, in p.FileQuery) (out p.Files, err error) {
	scope, args := c.scope()
	if in.OwnerID != "" {
		scope += " AND f.owner=?"
		args = append(args, in.OwnerID)
	}
	if in.Name != "" {
		scope += " AND instr(f.name,?)>0"
		args = append(args, in.Name)
	}
	out.Items, out.Total, err = page(c, in.Page, fileQuery+scope+" ORDER BY f.rowid DESC", args, c.scanFile)
	return
}
func handleUpload(c *request, in p.Upload) (p.File, error) {
	var zero p.File
	if !textOK(in.Name, 128) || strings.ContainsAny(in.Name, "/\\") || in.Name == "." || in.Name == ".." || len(in.Data) == 0 || len(in.Data) > blob.MaxBytes {
		return zero, bad("file")
	}
	if err := c.limit("files:"+c.session.User.ID, 60, 3600); err != nil {
		return zero, err
	}
	v := p.File{CanDelete: true, ID: random(20), OwnerID: c.session.User.ID, Name: in.Name, Size: int64(len(in.Data)), Digest: fmt.Sprintf("%x", digest(string(in.Data))), CreatedAt: c.now()}
	if err := c.s.cfg.Files.Put(c.ctx(), v.ID, in.Data); err != nil {
		return zero, fail(503, "storage_unavailable", "文件写入失败")
	}
	result, err := mutate(c, nil, v.ID, func(tx *sql.Tx) (p.File, error) {
		_, err := tx.ExecContext(c.ctx(), "INSERT INTO kit_files VALUES(?,?,?,?,?,?)", v.ID, v.OwnerID, v.Name, v.Size, v.Digest, v.CreatedAt)
		return v, err
	})
	if err != nil {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(c.ctx()), 5*time.Second)
		defer cancel()
		_ = c.s.cfg.Files.Delete(ctx, v.ID)
	}
	return result, err
}
func handleDownload(c *request, _ p.Empty) (out p.Download, err error) {
	scope, args := c.scope()
	out.File, err = c.scanFile(c.s.db.QueryRowContext(c.ctx(), fileQuery+scope+" AND f.id=?", append(args, c.path("id"))...))
	if err != nil {
		return
	}
	out.Data, err = c.s.cfg.Files.Get(c.ctx(), out.File.ID)
	if err != nil || int64(len(out.Data)) != out.File.Size || fmt.Sprintf("%x", digest(string(out.Data))) != out.File.Digest {
		return p.Download{}, fail(503, "file_unavailable", "文件不可用")
	}
	return
}
func handleDeleteFile(c *request, _ p.Empty) (p.Empty, error) {
	id := c.path("id")
	return mutate(c, nil, id, func(tx *sql.Tx) (p.Empty, error) {
		var owner string
		err := tx.QueryRowContext(c.ctx(), "SELECT owner FROM kit_files WHERE id=?", id).Scan(&owner)
		if err != nil {
			return p.Empty{}, err
		}
		if !c.canDeleteFile(owner) {
			return p.Empty{}, denied
		}
		if _, err = tx.ExecContext(c.ctx(), "DELETE FROM kit_files WHERE id=?", id); err != nil {
			return p.Empty{}, err
		}
		_, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_removed_files VALUES(?)", id)
		return p.Empty{}, err
	})
}
