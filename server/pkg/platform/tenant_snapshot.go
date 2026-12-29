package platform

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const snapshotSQL = "SELECT id,tenant_key,created_at,total_bytes,digest,driver,signature FROM kit_tenant_snapshots WHERE tenant_key=?"

var badCopy = fail(409, "snapshot_invalid", "备份校验失败，原实例不变")

type savedSnapshot struct {
	p.TenantSnapshot
	signature string
}

func scanSnapshot(row scanner) (v savedSnapshot, err error) {
	err = row.Scan(&v.ID, &v.Tenant, &v.CreatedAt, &v.Bytes, &v.Digest, &v.Driver, &v.signature)
	return
}
func tenantSnapshots(c *request, _ p.Empty) (out p.TenantSnapshots, err error) {
	out.Items, err = storage.List(c.ctx(), c.s.db, snapshotSQL+" ORDER BY created_at DESC,id LIMIT 100", []any{c.path("key")}, func(row scanner) (p.TenantSnapshot, error) { v, e := scanSnapshot(row); return v.TenantSnapshot, e })
	return
}
func reserveTenant(c *request, revision int64, restore bool) (tenantRecord, func(), error) {
	key := c.path("key")
	if !tenantPattern.MatchString(key) {
		return tenantRecord{}, nil, missing
	}
	m := c.s.tenants
	g := m.gate(key)
	g.mu.Lock()
	token := random(18)
	rec, err := mutate(c, revision, key, func(tx *sql.Tx) (tenantRecord, error) {
		r, e := scanTenant(tx.QueryRowContext(c.ctx(), selectTenant+" WHERE tenant_key=?"+lockRow(c.s.db), key))
		if e != nil {
			return r, e
		}
		if r.Revision != revision || r.maintenance != "" || r.State != "active" && r.State != "disabled" && r.State != "frozen" {
			return r, conflict
		}
		if restore && r.State == "active" {
			return r, fail(409, "freeze_first", "请先冻结或停用租户，再恢复备份")
		}
		r.maintenance = token
		return r, identity.Updated(tx.ExecContext(c.ctx(), "UPDATE kit_tenants SET maintenance=? WHERE tenant_key=? AND maintenance='' AND revision=?", token, key, revision))
	})
	if err != nil {
		g.mu.Unlock()
		return rec, nil, err
	}
	g.reset()
	return rec, func() {
		defer g.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.WithoutCancel(c.ctx()), 10*time.Second)
		defer cancel()
		_, _ = c.s.db.ExecContext(ctx, "UPDATE kit_tenants SET maintenance='' WHERE tenant_key=? AND maintenance=?", key, token)
	}, nil
}
func (m *tenantManager) snapshotPath(r tenantRecord, id string) string {
	return filepath.Join(m.root, r.Key, "backups", id+".kit")
}
func (m *tenantManager) signature(s p.TenantSnapshot) string {
	return identity.MAC(m.platform.auth.Secret, "snapshot/"+encoded(s))
}
func backupTenant(c *request, in p.Revision) (v p.TenantSnapshot, err error) {
	r, release, err := reserveTenant(c, in.Revision, false)
	if err != nil {
		return v, err
	}
	defer release()
	m := c.s.tenants
	v = p.TenantSnapshot{ID: random(20), Tenant: r.Key, CreatedAt: c.now(), Driver: r.Driver}
	name := m.snapshotPath(r, v.ID)
	parent := filepath.Dir(name)
	if err = os.MkdirAll(parent, 0700); err != nil {
		return v, err
	}
	tmp, err := os.MkdirTemp(parent, ".prepare-")
	if err != nil {
		return v, err
	}
	defer os.RemoveAll(tmp)
	if err = m.dump(c.ctx(), r, tmp); err != nil {
		return v, err
	}
	f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return v, err
	}
	h := sha256.New()
	err = m.pack(c.ctx(), io.MultiWriter(f, h), v.ID, []string{tmp, m.dir(r)})
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return v, err
	}
	info, err := os.Stat(name)
	if err != nil {
		return v, err
	}
	v.Bytes, v.Digest = info.Size(), hex.EncodeToString(h.Sum(nil))
	if err = m.unpack(c.ctx(), r, v, ""); err != nil {
		return v, err
	}
	return mutate(c, in, v.ID, func(tx *sql.Tx) (p.TenantSnapshot, error) {
		_, e := tx.ExecContext(c.ctx(), "INSERT INTO kit_tenant_snapshots(id,tenant_key,created_at,total_bytes,digest,driver,signature) VALUES(?,?,?,?,?,?,?)", v.ID, v.Tenant, v.CreatedAt, v.Bytes, v.Digest, v.Driver, m.signature(v))
		return v, e
	})
}
func restoreTenant(c *request, in p.RestoreSnapshot) (p.Tenant, error) {
	var zero p.Tenant
	if in.Confirm != c.path("key") {
		return zero, bad("confirm")
	}
	r, release, err := reserveTenant(c, in.Revision, true)
	if err != nil {
		return zero, err
	}
	defer release()
	m := c.s.tenants
	b, err := scanSnapshot(c.s.db.QueryRowContext(c.ctx(), snapshotSQL+" AND id=?", r.Key, c.path("id")))
	if err != nil {
		return zero, err
	}
	if b.Driver != r.Driver || !hmac.Equal([]byte(b.signature), []byte(m.signature(b.TenantSnapshot))) {
		return zero, badCopy
	}
	r.store = random(18)
	r.Revision++
	if r.Driver != "sqlite" {
		if !tenantPattern.MatchString(in.Target) || in.Target == r.ref || m.dsn(r.Key, in.Target) == "" {
			return zero, fail(400, "restore_target", "请提供新的恢复库标识并配置空库连接")
		}
		r.ref = in.Target
	}
	dir := m.dir(r)
	if err = os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		return zero, err
	}
	if err = os.Mkdir(dir, 0700); err != nil {
		return zero, err
	}
	if err = m.unpack(c.ctx(), r, b.TenantSnapshot, dir); err != nil {
		return zero, err
	}
	if err = m.recoverDB(c.ctx(), r); err != nil {
		return zero, err
	}
	app, err := m.open(c.ctx(), r, false)
	if err != nil {
		return zero, badCopy
	}
	err = app.Ready(c.ctx())
	_ = app.Close()
	if err != nil {
		return zero, badCopy
	}
	return mutate(c, in, b.ID, func(tx *sql.Tx) (p.Tenant, error) {
		err := identity.Updated(tx.ExecContext(c.ctx(), "UPDATE kit_tenants SET store_id=?,db_ref=?,revision=revision+1,maintenance='',next_task=0 WHERE tenant_key=? AND maintenance=? AND revision=?", r.store, r.ref, r.Key, r.maintenance, in.Revision))
		return r.view(c.now()), err
	})
}

// 分块封装防止大文件占满内存。记录序号和快照 ID 绑定每个块，清单再校验整个文件。
type snapshotEntry struct {
	Path string
	Size int64
}

func (m *tenantManager) pack(ctx context.Context, w io.Writer, id string, dirs []string) error {
	seq := 0
	put := func(b []byte) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		text, err := m.box.Seal(b, id+"/"+strconv.Itoa(seq))
		seq++
		if err != nil {
			return err
		}
		_, err = io.WriteString(w, text+"\n")
		return err
	}
	buf := make([]byte, 256<<10)
	for i, dir := range dirs {
		if err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, e error) error {
			if e != nil {
				return e
			}
			rel, e := filepath.Rel(dir, path)
			if e != nil {
				return e
			}
			if rel == "." {
				return nil
			}
			rel = filepath.ToSlash(rel)
			if i == 1 && (rel == "system.db" || strings.HasPrefix(rel, "system.db-") || rel == "records.kit") {
				return nil
			}
			if d.IsDir() {
				return nil
			}
			info, e := d.Info()
			if e != nil || !info.Mode().IsRegular() || !fs.ValidPath(rel) {
				return badCopy
			}
			if err := put([]byte(encoded(snapshotEntry{rel, info.Size()}))); err != nil {
				return err
			}
			f, e := os.Open(path)
			if e != nil {
				return e
			}
			defer f.Close()
			for left := info.Size(); left > 0; {
				part := buf[:min(int64(len(buf)), left)]
				if _, e = io.ReadFull(f, part); e != nil {
					return e
				}
				if e = put(part); e != nil {
					return e
				}
				left -= int64(len(part))
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return put(nil)
}
func (m *tenantManager) unpack(ctx context.Context, r tenantRecord, v p.TenantSnapshot, out string) error {
	f, err := os.Open(m.snapshotPath(r, v.ID))
	if err != nil {
		return badCopy
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || st.Size() != v.Bytes {
		return badCopy
	}
	h := sha256.New()
	scan := bufio.NewScanner(io.TeeReader(f, h))
	scan.Buffer(nil, 512<<10)
	seq := 0
	read := func() ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !scan.Scan() {
			return nil, badCopy
		}
		data, err := m.box.Open(scan.Text(), v.ID+"/"+strconv.Itoa(seq))
		seq++
		if err != nil {
			return nil, badCopy
		}
		return data, nil
	}
	for {
		raw, err := read()
		if err != nil {
			return err
		}
		if len(raw) == 0 {
			break
		}
		var ent snapshotEntry
		if json.Unmarshal(raw, &ent) != nil || ent.Size < 0 || !fs.ValidPath(ent.Path) || ent.Path == "." || strings.ContainsAny(ent.Path, "\\:") {
			return badCopy
		}
		if err := func() error {
			var dest io.Writer = io.Discard
			var file *os.File
			if out != "" {
				path := filepath.Join(out, filepath.FromSlash(ent.Path))
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					return err
				}
				file, err = os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
				if err != nil {
					return err
				}
				defer file.Close()
				dest = file
			}
			for left := ent.Size; left > 0; {
				data, e := read()
				if e != nil || len(data) == 0 || int64(len(data)) > left {
					return badCopy
				}
				if _, e = dest.Write(data); e != nil {
					return e
				}
				left -= int64(len(data))
			}
			if file != nil {
				return file.Sync()
			}
			return nil
		}(); err != nil {
			return err
		}
	}
	if scan.Scan() || scan.Err() != nil || hex.EncodeToString(h.Sum(nil)) != v.Digest {
		return badCopy
	}
	return nil
}
func (m *tenantManager) dump(ctx context.Context, r tenantRecord, dir string) error {
	app, err := m.open(ctx, r, false)
	if err != nil {
		return err
	}
	defer app.Close()
	if r.Driver != "sqlite" {
		return m.logical(ctx, app.db, dir, false)
	}
	dest := filepath.Join(dir, "system.db")
	if _, err = app.db.ExecContext(ctx, "VACUUM INTO ?", dest); err != nil {
		return err
	}
	return checkSQLite(ctx, storage.Options{Driver: storage.SQLite, DSN: dest})
}
func (m *tenantManager) recoverDB(ctx context.Context, r tenantRecord) error {
	if r.Driver == "sqlite" {
		return checkSQLite(ctx, m.options(r))
	}
	app, err := m.open(ctx, r, true)
	if err != nil {
		return fail(409, "restore_target", "请检查新数据库连接及空库状态")
	}
	defer app.Close()
	if err = m.logical(ctx, app.db, m.dir(r), true); err != nil {
		return err
	}
	return os.Remove(filepath.Join(m.dir(r), "records.kit"))
}
func checkSQLite(ctx context.Context, opts storage.Options) error {
	db, err := storage.OpenApplication(ctx, opts)
	if err != nil {
		return err
	}
	defer db.Close()
	var result string
	if err = db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&result); err != nil || result != "ok" {
		return badCopy
	}
	if err = db.QueryRowContext(ctx, "PRAGMA foreign_key_check").Scan(&result); !errors.Is(err, sql.ErrNoRows) {
		return badCopy
	}
	return nil
}
