package platform

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strings"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// 单独记录已装配过的资源，避免重启时覆盖管理员的修改或重新添加已删除的配置。
const pluginResourceSchema = `CREATE TABLE kit_plugin_resources(
    resource_kind VARCHAR(32) NOT NULL,resource_key VARCHAR(64) NOT NULL,plugin_key VARCHAR(64) NOT NULL,
    PRIMARY KEY(resource_kind,resource_key)
);`

func hasDefaults(pl Plugin) bool { return len(pl.Defaults)+len(pl.Templates) > 0 }
func validateDefaults(pl Plugin) error {
	seen := map[string]bool{}
	check := func(kind, key string) bool {
		k := kind + "/" + key
		if !strings.HasPrefix(key, pl.Key+"_") || seen[k] {
			return false
		}
		seen[k] = true
		return true
	}
	for _, v := range pl.Defaults {
		if !check(v.Kind, v.Key) || v.Revision != 0 || validateConfigValue(v.Kind, v.Key, p.ConfigChange{Value: v.Value}) != nil {
			return fmt.Errorf("插件 %s 参数或字典无效 %s", pl.Key, v.Key)
		}
	}
	for _, v := range pl.Templates {
		if !check("template", v.Key) || v.Version != 0 || validateNoticeTemplate(v) != nil {
			return fmt.Errorf("插件 %s 通知模板无效 %s", pl.Key, v.Key)
		}
	}
	return nil
}
func (s *Server) seedPlugin(ctx context.Context, pl Plugin) error {
	if !hasDefaults(pl) {
		return nil
	}
	return storage.Write(ctx, s.db, func(tx *sql.Tx) error {
		if err := s.lockSystem(ctx, tx); err != nil {
			return err
		}
		register := func(kind, key string) (bool, error) {
			var existing string
			err := tx.QueryRowContext(ctx, "SELECT plugin_key FROM kit_plugin_resources WHERE resource_kind=? AND resource_key=?", kind, key).Scan(&existing)
			if err == nil && existing != pl.Key {
				return false, fmt.Errorf("资源 %s/%s 属于另一个插件", kind, key)
			}
			if err != sql.ErrNoRows {
				return false, err
			}
			_, err = tx.ExecContext(ctx, "INSERT INTO kit_plugin_resources VALUES(?,?,?)", kind, key, pl.Key)
			return true, err
		}
		c := &request{r: new(http.Request).WithContext(ctx), s: s, op: Operation{Name: "InstallPlugin"}}
		for _, v := range pl.Defaults {
			fresh, err := register(v.Kind, v.Key)
			if err != nil {
				return err
			}
			if !fresh {
				continue
			}
			var exists bool
			if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM kit_config WHERE kind=? AND "key"=?)`, v.Kind, v.Key).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				if _, err = saveConfigValue(c, tx, v.Kind, v.Key, p.ConfigChange{Value: v.Value}, nil); err != nil {
					return err
				}
			}
		}
		for _, v := range pl.Templates {
			fresh, err := register("template", v.Key)
			if err != nil {
				return err
			}
			if !fresh {
				continue
			}
			var exists bool
			if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM kit_message_templates WHERE template_key=?)", v.Key).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				v.CreatedAt = s.now()
				v.Version = 1
				if _, err = tx.ExecContext(ctx, "INSERT INTO kit_message_templates(template_key,version_no,published,created_at,payload) VALUES(?,?,?,?,?)", v.Key, v.Version, v.Published, v.CreatedAt, encoded(v)); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
