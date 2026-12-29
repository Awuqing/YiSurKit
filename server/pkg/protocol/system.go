package protocol

import (
	"github.com/Awuqing/YiSurKit/server/pkg/cache"
	"github.com/Awuqing/YiSurKit/server/pkg/codegen"
)

type Spec = codegen.Spec
type Result = codegen.Result
type Templates struct {
	Items []Spec `json:"items"`
}

// StartupModules 区分当前进程的装配和下一次构建使用的项目默认值。
type StartupModules struct {
	Offer    *ModuleOffer    `json:"offer,omitempty"`
	Items    []ModuleInfo    `json:"items"`
	Active   string          `json:"active"`
	Project  bool            `json:"project"`
	Defaults *ModuleDefaults `json:"defaults,omitempty"`
}
type ModuleDefaults struct {
	Profile     string `json:"profile" v:"max-length:32768"`
	Fingerprint string `json:"fingerprint" v:"max-length:64"`
}

type WorkspaceQuery struct {
	Search string `json:"search,omitempty" in:"query" v:"max-length:40"`
}

// GeneratorWorkspace 只在本地项目模式提供可接入的目录、角色和表结构。
type GeneratorWorkspace struct {
	Tools   bool            `json:"tools,omitempty"`
	Enabled bool            `json:"enabled"`
	Limited bool            `json:"limited"`
	Tables  []codegen.Table `json:"tables"`
	Folders []Menu          `json:"folders"`
	Roles   []Role          `json:"roles"`
	Modules []string        `json:"modules"`
}
type ModuleGrant struct {
	Role     string   `json:"role"`
	Revision int64    `json:"revision"`
	Actions  []string `json:"actions"`
}
type ModuleRequest struct {
	Spec   Spec          `json:"spec"`
	Grants []ModuleGrant `json:"grants,omitempty"`
}
type ModuleReceipt struct {
	Rebuild     bool     `json:"rebuild,omitempty"`
	Path        string   `json:"path"`
	Route       string   `json:"route"`
	Permissions []string `json:"permissions"`
}

type Archive struct {
	Filename string `json:"filename"`
	Data     []byte `json:"data"`
}
type Monitor struct {
	StartedAt  int64          `json:"startedAt"`
	Now        int64          `json:"now"`
	Goroutines int            `json:"goroutines"`
	HeapBytes  uint64         `json:"heapBytes"`
	Storage    string         `json:"storage"`
	API        APIStatus      `json:"api"`
	Database   DatabaseStatus `json:"database"`
	Cache      cache.Stats    `json:"cache"`
}
type APIStatus struct {
	Requests  int64 `json:"requests"`
	Failures  int64 `json:"failures"`
	AverageMs int64 `json:"averageMs"`
	LongestMs int64 `json:"longestMs"`
}
type DatabaseStatus struct {
	Reachable bool  `json:"reachable"`
	LatencyMs int64 `json:"latencyMs"`
	Open      int   `json:"open"`
	InUse     int   `json:"inUse"`
	MaxOpen   int   `json:"maxOpen"`
	WaitCount int64 `json:"waitCount"`
}
type Profile struct {
	Name     string `json:"name"`
	Email    string `json:"email"`
	Revision int64  `json:"revision"`
}
