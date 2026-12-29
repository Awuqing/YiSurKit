// Package assembly 汇集宿主在编译时注册的插件。服务和离线工具使用同一份清单。
package assembly

import (
	_ "embed"
	"os"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/datasources"
	"github.com/Awuqing/YiSurKit/server/pkg/platform"
)

//go:embed modules.txt
var profile string

var Plugins []platform.Plugin
var SourceProviders []datasources.Provider

func Default() string {
	if v := strings.TrimSpace(os.Getenv("YISURKIT_MODULES")); v != "" {
		return v
	}
	return strings.TrimSpace(profile)
}
