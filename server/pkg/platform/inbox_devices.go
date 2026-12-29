package platform

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const pushDevicesSchema = `CREATE TABLE kit_message_devices(
 id VARCHAR(32) PRIMARY KEY,user_id VARCHAR(128) NOT NULL,label VARCHAR(128) NOT NULL,platform VARCHAR(24) NOT NULL,
 token_key VARCHAR(128) NOT NULL UNIQUE,token_box TEXT NOT NULL,updated_at BIGINT NOT NULL,revision BIGINT NOT NULL,
 FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE);
CREATE INDEX kit_message_device_accounts ON kit_message_devices(user_id);
`

const defaultPushSchema = `
ALTER TABLE kit_message_settings ADD COLUMN push_key VARCHAR(128) NOT NULL DEFAULT '';
CREATE INDEX kit_message_default_push ON kit_message_settings(push_key);
`

// 旧版只保存默认设备的密文。补齐独立用途的不可逆索引，重复绑定保留原值但不再投递。
func (s *Server) indexDefaultPush(ctx context.Context) error {
	type binding struct{ user, box string }
	for {
		rows, err := storage.List(ctx, s.db, "SELECT user_id,push_box FROM kit_message_settings WHERE push_box<>'' AND push_key='' ORDER BY user_id LIMIT 100", nil, func(row scanner) (v binding, e error) { e = row.Scan(&v.user, &v.box); return })
		if err != nil || len(rows) == 0 {
			return err
		}
		keys, err := s.contactKeys()
		if err != nil {
			return err
		}
		if err = storage.Write(ctx, s.db, func(tx *sql.Tx) error {
			for _, v := range rows {
				token, err := keys.Open(v.user+":push", v.box)
				if err != nil {
					return err
				}
				if _, err = tx.ExecContext(ctx, "UPDATE kit_message_settings SET push_key=? WHERE user_id=? AND push_key='' AND push_box=?", s.tokenKey(token), v.user, v.box); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
}

// 默认标识和具名设备共享唯一性检查。写入已经持有系统锁，投递时再复查存量冲突。
func pushConflict(ctx context.Context, db reader, key, user, device string) (bool, error) {
	owner := ""
	if device == "" {
		owner = user
	}
	var used bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM kit_message_settings WHERE push_key=? AND user_id<>?)
 OR EXISTS(SELECT 1 FROM kit_message_devices WHERE token_key=? AND id<>?)`, key, owner, key, device).Scan(&used)
	return used, err
}

func userPushDevices(ctx context.Context, db reader, uid string) ([]p.PushDevice, error) {
	return storage.List(ctx, db, "SELECT id,label,platform,updated_at,revision FROM kit_message_devices WHERE user_id=? ORDER BY updated_at DESC,id", []any{uid}, func(r scanner) (item p.PushDevice, err error) {
		err = r.Scan(&item.ID, &item.Name, &item.Platform, &item.UpdatedAt, &item.Revision)
		return
	})
}
func (s *Server) tokenKey(token string) string {
	return identity.MAC(s.auth.Secret, "push-token:"+token)
}
func registerPushDevice(c *request, in p.PushRegistration) (p.PushDevice, error) {
	if c.s.cfg.Senders["push"] == nil || !textOK(in.Name, 48) || len(in.Name) > 128 || !slices.Contains([]string{"ios", "android", "web", "other"}, in.Platform) || !textOK(in.Token, 1024) || strings.TrimSpace(in.Token) != in.Token || in.Revision < 0 || (in.ID == "") != (in.Revision == 0) {
		return p.PushDevice{}, bad("device")
	}
	id := in.ID
	if id == "" {
		id = identity.ID()
	}
	return mutate(c, nil, id, func(tx *sql.Tx) (p.PushDevice, error) {
		if err := c.confirmedLogin(); err != nil {
			return p.PushDevice{}, err
		}
		uid := c.login.UserID
		keys, err := c.s.contactKeys()
		if err != nil {
			return p.PushDevice{}, err
		}
		key := c.s.tokenKey(in.Token)
		if used, err := pushConflict(c.ctx(), tx, key, uid, id); err != nil {
			return p.PushDevice{}, err
		} else if used {
			return p.PushDevice{}, fail(409, "push_registered", "该设备标识已被使用")
		}
		box, err := keys.Seal(uid+":push:"+id, in.Token)
		if err != nil {
			return p.PushDevice{}, err
		}
		out := p.PushDevice{ID: id, Name: in.Name, Platform: in.Platform, UpdatedAt: c.now(), Revision: in.Revision + 1}
		if in.Revision > 0 {
			return out, revisionUpdated(tx.ExecContext(c.ctx(), `UPDATE kit_message_devices SET label=?,platform=?,token_key=?,token_box=?,updated_at=?,revision=revision+1 WHERE id=? AND user_id=? AND revision=?`, in.Name, in.Platform, key, box, c.now(), id, uid, in.Revision))
		}
		var n int
		if err = tx.QueryRowContext(c.ctx(), "SELECT COUNT(*) FROM kit_message_devices WHERE user_id=?", uid).Scan(&n); err != nil {
			return out, err
		}
		if n >= 8 {
			return out, fail(409, "push_limit", "最多同时绑定 8 台推送设备")
		}
		return out, revisionUpdated(tx.ExecContext(c.ctx(), `INSERT INTO kit_message_devices(id,user_id,label,platform,token_key,token_box,updated_at,revision) VALUES(?,?,?,?,?,?,?,1)`, id, uid, in.Name, in.Platform, key, box, c.now()))
	})
}

func revokePushDevice(c *request, in p.Revision) (p.Empty, error) {
	id := c.path("id")
	return mutate(c, nil, id, func(tx *sql.Tx) (p.Empty, error) {
		return p.Empty{}, identity.Updated(tx.ExecContext(c.ctx(), "DELETE FROM kit_message_devices WHERE id=? AND user_id=? AND revision=?", id, c.login.UserID, in.Revision))
	})
}

// 每台设备拥有独立的投递、退避与回执。沿用原来按接收者和渠道去重的唯一约束。
func deliveryChannels(ctx context.Context, tx *sql.Tx, uid string, pref contactSettings, channels []string) ([]string, error) {
	if !slices.Contains(channels, "push") {
		return channels, nil
	}
	devices, err := userPushDevices(ctx, tx, uid)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(channels)+len(devices))
	for _, channel := range channels {
		if channel != "push" || pref.push != "" || len(devices) == 0 {
			out = append(out, channel)
		}
	}
	for _, device := range devices {
		out = append(out, "push:"+device.ID)
	}
	return out, nil
}
