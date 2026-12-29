package platform

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/maintenance"
	"github.com/Awuqing/YiSurKit/server/pkg/notify"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

// OfflineBackup 可在源库不可用时使用。cfg 只用于提供已编译的模块和必要的站点配置，
// 不会连接 cfg.Database 或使用源站的缓存、文件服务和消息渠道。
func OfflineBackup(ctx context.Context, cfg Config, id, sha string, restore bool) (p.BackupRun, error) {
	var v p.BackupRun
	if cfg.TenantKey != "" || cfg.Mode != "" && cfg.Mode != Single || !drillID.MatchString(id) {
		return v, maintenance.ErrInvalid
	}
	cfg.Mode, cfg.Database, cfg.DatabaseOptions.DSN = Single, "", ""
	cfg.Clock, cfg.Senders = time.Now, map[string]notify.Sender{}
	s := &Server{cfg: cfg, modules: map[string]any{}}
	vault, err := maintenance.Existing(s.env("BACKUP_DIR"), []byte(s.env("BACKUP_KEY")))
	if err != nil {
		return v, err
	}
	seal, err := vault.Lookup(id, sha)
	if err != nil {
		return v, err
	}
	x := &maintenanceRuntime{vault: vault}
	s.modules["maintenance"] = x
	work, cancel := context.WithTimeout(ctx, backupTimeout)
	defer cancel()
	m, err := s.readBackup(work, id, seal, nil)
	if err != nil {
		return v, maintenance.ErrInvalid
	}
	v = p.BackupRun{ID: random(20), Snapshot: id, Kind: "verify", CreatedAt: s.now(), State: "succeeded", Digest: seal.SHA256, Bytes: seal.Bytes,
		Files: m.Files, FileBytes: m.FileBytes, Tables: len(m.Layout), Records: m.Records}
	if !restore {
		return v, nil
	}
	if !m.Local && (len(cfg.Secret) < 32 || m.Site != identity.MAC(cfg.Secret, "maintenance/"+id)) {
		return p.BackupRun{}, maintenance.ErrInvalid
	}
	cfg.Local = m.Local
	if cfg.Local && cfg.AdminPhone == "" {
		cfg.AdminPhone = "19900000001"
	}
	if !identity.ValidPhone(cfg.AdminPhone) || !slices.Contains(m.Modules, "maintenance") {
		return p.BackupRun{}, maintenance.ErrInvalid
	}
	cfg.Modules = m.Modules
	if err = cfg.enableModules(); err != nil {
		return p.BackupRun{}, errors.New("当前程序没有匹配的模块")
	}
	s.cfg = cfg
	s.configureDrill(x, m.Driver)
	v.Kind = "drill"
	result := s.drill(work, v, m)
	if result != "" {
		v.State, v.Reason = "failed", result
		return v, errors.New("隔离演练失败，请核对目标空库、可信版本、模块和目录权限")
	}
	v.EndedAt = s.now()
	return v, nil
}
