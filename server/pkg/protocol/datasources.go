package protocol

// SourceNode 只保存别名和池参数。连接串、允许读取的表和列由部署环境提供。
type SourceNode struct {
	Key      string   `json:"key"`
	Title    string   `json:"title"`
	Driver   string   `json:"driver"`
	Enabled  bool     `json:"enabled"`
	Roles    []string `json:"roles,omitempty"`
	MaxOpen  int      `json:"maxOpen"`
	MaxIdle  int      `json:"maxIdle"`
	Lifetime int      `json:"lifetime"`
	Timeout  int      `json:"timeout"`
	Revision int64    `json:"revision"`
}

type SourceColumn struct {
	Mask    string   `json:"mask,omitempty"`
	Key     string   `json:"key"`
	Title   string   `json:"title"`
	Numeric bool     `json:"numeric,omitempty"`
	Filter  bool     `json:"filter,omitempty"`
	Roles   []string `json:"roles,omitempty"`
}
type SourceTable struct {
	Key     string         `json:"key"`
	Columns []SourceColumn `json:"columns"`
}
type SourceProbe struct {
	Tables    []SourceTable `json:"tables"`
	ElapsedMs int64         `json:"elapsedMs"`
}
type SourceDataset struct {
	Key          string         `json:"key"`
	Title        string         `json:"title"`
	Node         string         `json:"node,omitempty"`
	Table        string         `json:"table,omitempty"`
	Columns      []SourceColumn `json:"columns"`
	UserField    string         `json:"userField,omitempty"`
	Enabled      bool           `json:"enabled"`
	Designer     bool           `json:"designer"`
	Export       bool           `json:"export"`
	Roles        []string       `json:"roles,omitempty"`
	CacheSeconds int            `json:"cacheSeconds"`
	Revision     int64          `json:"revision"`
}
type SourceCatalog struct {
	Drivers  []SourceOption  `json:"drivers,omitempty"`
	Nodes    []SourceNode    `json:"nodes"`
	Datasets []SourceDataset `json:"datasets"`
	Roles    []SourceOption  `json:"roles"`
}
type SourceOption struct {
	Key   string `json:"key"`
	Title string `json:"title"`
}
type SourceValue struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}
type SourceRequest struct {
	Filters []SourceValue `json:"filters,omitempty"`
	Offset  int           `json:"offset,omitempty"`
	Limit   int           `json:"limit,omitempty"`
}
type SourceRow struct {
	Values []string `json:"values"`
	Nulls  []int    `json:"nulls,omitempty"`
}
type SourcePage struct {
	Columns []SourceColumn `json:"columns"`
	Rows    []SourceRow    `json:"rows"`
	More    bool           `json:"more"`
	Cached  bool           `json:"cached"`
}
type SourceHealth struct {
	Key       string `json:"key"`
	Healthy   bool   `json:"healthy"`
	MaxOpen   int    `json:"maxOpen"`
	Open      int    `json:"open"`
	InUse     int    `json:"inUse"`
	Idle      int    `json:"idle"`
	WaitCount int64  `json:"waitCount"`
	WaitMs    int64  `json:"waitMs"`
	LatencyMs int64  `json:"latencyMs"`
}
type SourceRun struct {
	ID         string `json:"id"`
	Operation  string `json:"operation,omitempty"`
	RequestID  string `json:"requestId,omitempty"`
	Actor      string `json:"actor,omitempty"`
	Node       string `json:"node"`
	Dataset    string `json:"dataset"`
	Purpose    string `json:"purpose"`
	State      string `json:"state"`
	Count      int    `json:"count"`
	DurationMs int64  `json:"durationMs"`
	CreatedAt  int64  `json:"createdAt"`
}
type SourceCacheGroup struct {
	Prefix   string `json:"prefix"`
	Title    string `json:"title"`
	Seconds  int    `json:"seconds"`
	Keys     int    `json:"keys"`
	Bytes    int64  `json:"bytes"`
	Requests int64  `json:"requests"`
	Hits     int64  `json:"hits"`
	Slow     int64  `json:"slow"`
	Errors   int64  `json:"errors"`
}
type SourceUsage struct {
	Nodes       []SourceHealth     `json:"nodes"`
	Runs        []SourceRun        `json:"runs"`
	Groups      []SourceCacheGroup `json:"groups"`
	Backend     string             `json:"backend"`
	Healthy     bool               `json:"healthy"`
	LatencyMs   int64              `json:"latencyMs"`
	MemoryBytes int64              `json:"memoryBytes"`
	Connections int                `json:"connections"`
}
type SourcePurge struct {
	Prefix string `json:"prefix"`
}
type SourceInvalidation struct {
	Removed int  `json:"removed"`
	Pending bool `json:"pending"`
}
