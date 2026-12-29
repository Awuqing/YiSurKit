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
		q += ` AND replace("key",?,'')<>"key"`
		args = append(args, in.Key)
	}
	out.Items, out.Total, err = page(c, in.Page, q+` ORDER BY kind,"key"`, args, scanConfig)
	return
}
func handleSaveConfig(c *request, in p.ConfigChange) (p.Config, error) {
	key, kind := c.path("key"), c.path("kind")
	return mutate(c, in, kind+"/"+key, func(tx *sql.Tx) (p.Config, error) {
		return saveConfigValue(c, tx, kind, key, in, nil)
	})
}
func validateConfigValue(kind, key string, in p.ConfigChange) error {
	if !validKey(key) || len(in.Value) > 65535 || !json.Valid(in.Value) || strings.TrimSpace(string(in.Value)) == "null" {
		return bad("config")
	}
	switch kind {
	case "dictionary":
		var items map[string]string
		if json.Unmarshal(in.Value, &items) != nil || len(items) == 0 {
			return bad("dictionary")
		}
		for k, v := range items {
			if !validKey(k) || !textOK(v, 128) {
				return bad("dictionary")
			}
		}
	case "parameter", "setting":
	default:
		return bad("kind")
	}
	return nil
}
func saveConfigValue(c *request, tx *sql.Tx, kind, key string, in p.ConfigChange, nodes []p.DictNode) (p.Config, error) {
	var zero p.Config
	if err := validateConfigValue(kind, key, in); err != nil {
		return zero, err
	}
	before, err := configSnapshot(c, tx, kind, key)
	if err != nil {
		return zero, err
	}
	var r sql.Result

	if in.Revision == 0 {
		rev := int64(1)
		if c.s.controls() != nil {
			if err = tx.QueryRowContext(c.ctx(), "SELECT COALESCE(MAX(revision),0)+1 FROM kit_config_log WHERE kind=? AND config_key=?", kind, key).Scan(&rev); err != nil {
				return zero, err
			}
		}
		r, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_config VALUES(?,?,?,?)", kind, key, string(in.Value), rev)
	} else {
		r, err = tx.ExecContext(c.ctx(), `UPDATE kit_config SET value=?,revision=revision+1 WHERE kind=? AND "key"=? AND revision=?`, string(in.Value), kind, key, in.Revision)
	}
	if e := revisionUpdated(r, err); e != nil {
		return zero, e
	}

	if c.s.controls() != nil {
		if kind == "dictionary" {
			if err = updateNodes(c, tx, key, in.Value, nodes); err != nil {
				return zero, err
			}
		}
		after, err := configSnapshot(c, tx, kind, key)
		if err != nil {
			return zero, err
		}
		v, err := scanConfig(tx.QueryRowContext(c.ctx(), `SELECT * FROM kit_config WHERE kind=? AND "key"=?`, kind, key))
		if err != nil {
			return zero, err
		}
		return v, recordConfig(c, tx, kind, key, v.Revision, before, after)
	}
	return scanConfig(tx.QueryRowContext(c.ctx(), `SELECT * FROM kit_config WHERE kind=? AND "key"=?`, kind, key))
}
func handleAudit(c *request, in p.AuditQuery) (p.Audits, error) {
	return ListAudits(c.ctx(), c.s.db, c.actor, in)
}

const fileQuery = `SELECT f.id,f.owner,f.name,f.size,f.digest,f.created FROM kit_files f JOIN kit_accounts u ON u.id=f.owner WHERE `

func (c *request) fileView() (string, []any) {
	if c.s.oxs() != nil {
		where, args, _ := c.oxsWhere("active", "")
		return "SELECT f.id,f.owner,f.name,f.size,f.digest,f.created" + oxsJoin + where + " AND f.size<=?", append(args, blob.MaxBytes)
	}
	scope, args := c.scope()
	scope, args = c.withSharedFiles(scope, args, false)
	return fileQuery + scope, args
}

func (c *request) canDeleteFile(owner string) bool {
	return owner == c.session.User.ID || c.session.Role.Key == "admin"
}
func (c *request) scanFile(row scanner) (v p.File, err error) {
	err = row.Scan(&v.ID, &v.OwnerID, &v.Name, &v.Size, &v.Digest, &v.CreatedAt)
	v.CanDelete = c.canDeleteFile(v.OwnerID)
	return
}
func handleFiles(c *request, in p.FileQuery) (out p.Files, err error) {
	scope, args := c.fileView()
	if in.OwnerID != "" {
		scope += " AND f.owner=?"
		args = append(args, in.OwnerID)
	}
	if in.Name != "" {
		scope += " AND replace(f.name,?,'')<>f.name"
		args = append(args, in.Name)
	}
	out.Items, out.Total, err = page(c, in.Page, scope+" ORDER BY f.rowid DESC", args, c.scanFile)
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
	if x := c.s.oxs(); x != nil {
		return x.upload(c, v, in.Data)
	}
	if !c.s.embedded {
		if err := c.s.scanUpload(c.ctx(), in.Data); err != nil {
			return zero, err
		}
	}
	if err := c.s.cfg.Files.Put(c.ctx(), v.ID, in.Data); err != nil {
		return zero, fail(503, "storage_unavailable", "文件写入失败")
	}
	result, err := mutate(c, nil, v.ID, func(tx *sql.Tx) (p.File, error) {
		if !c.s.embedded {
			if err := c.s.checkStorage(c.ctx(), tx, v.Size); err != nil {
				return zero, err
			}
		}
		_, err := tx.ExecContext(c.ctx(), "INSERT INTO kit_files(id,owner,name,size,digest,created) VALUES(?,?,?,?,?,?)", v.ID, v.OwnerID, v.Name, v.Size, v.Digest, v.CreatedAt)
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
	q, args := c.fileView()
	out.File, err = c.scanFile(c.s.db.QueryRowContext(c.ctx(), q+" AND f.id=?", append(args, c.path("id"))...))
	if err != nil {
		return
	}
	out.Data, err = c.s.cfg.Files.Get(c.ctx(), out.File.ID)
	if err != nil || int64(len(out.Data)) != out.File.Size || fmt.Sprintf("%x", digest(string(out.Data))) != out.File.Digest {
		return p.Download{}, fail(503, "file_unavailable", "文件不可用")
	}
	if x := c.s.oxs(); x != nil {
		_, err = mutate(c, nil, out.File.ID, func(tx *sql.Tx) (p.Empty, error) {
			q, args := c.fileView()
			if _, e := c.scanFile(tx.QueryRowContext(c.ctx(), q+" AND f.id=? AND f.digest=?", append(args, out.File.ID, out.File.Digest)...)); e != nil {
				return p.Empty{}, e
			}
			loc, e := location(c.ctx(), tx, out.File.ID)
			if e != nil {
				return p.Empty{}, e
			}
			return p.Empty{}, x.usage(c.ctx(), tx, loc.Node.Alias, 1, 0, out.File.Size)
		})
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
		if c.s.oxs() != nil {
			q, args := c.fileView()
			if _, err = c.scanFile(tx.QueryRowContext(c.ctx(), q+" AND f.id=?", append(args, id)...)); err != nil {
				return p.Empty{}, err
			}
			return p.Empty{}, c.s.oxsPurge(c.ctx(), tx, id)
		}
		if !c.s.embedded {
			// 精简站点也可能已启用表单或工单。未安装媒体库时不查询其目录表。
			usage, e := c.s.oxsUsage(c.ctx(), tx)
			if e != nil {
				return p.Empty{}, e
			}
			if e = usage.check(c.ctx(), tx, id, false); e != nil {
				return p.Empty{}, e
			}
		}
		if _, err = tx.ExecContext(c.ctx(), "DELETE FROM kit_files WHERE id=?", id); err != nil {
			return p.Empty{}, err
		}
		_, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_removed_files VALUES(?)", id)
		return p.Empty{}, err
	})
}
