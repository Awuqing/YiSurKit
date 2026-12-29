package oxs

import (
	"context"
	"fmt"
	"github.com/Awuqing/YiSurKit/server/pkg/blob"
)

// Scope 再按租户隔离实体键。即便两站点选择同一桶并使用相同凭据，同名对象也互不覆盖。
// 使用长度标记消除带下划线的租户标识间的前缀歧义。主站原有键不变。
func Scope(store blob.Store, tenant string) blob.Store {
	if tenant == "" {
		return store
	}
	return &scoped{store, fmt.Sprintf("tenant_%d_%s_", len(tenant), tenant)}
}

type scoped struct {
	inner  blob.Store
	prefix string
}

func (s *scoped) Put(ctx context.Context, key string, b []byte) error {
	return s.inner.Put(ctx, s.prefix+key, b)
}
func (s *scoped) Get(ctx context.Context, key string) ([]byte, error) {
	return s.inner.Get(ctx, s.prefix+key)
}
func (s *scoped) Delete(ctx context.Context, key string) error {
	return s.inner.Delete(ctx, s.prefix+key)
}
