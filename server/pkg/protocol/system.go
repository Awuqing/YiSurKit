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
