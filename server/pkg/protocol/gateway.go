package protocol

type EndpointRule struct {
	Deprecated   bool   `json:"deprecated"`
	DeprecatedAt int64  `json:"deprecatedAt,omitempty"`
	Successor    string `json:"successor,omitempty"`
	Name         string `json:"name"`
	Title        string `json:"title"`
	Group        string `json:"group"`
	Disabled     bool   `json:"disabled"`
	PerMinute    int    `json:"perMinute"`
	Needed       string `json:"needed"`
	Revision     int64  `json:"revision"`
}
type EndpointInfo struct {
	Limitable      bool         `json:"limitable"`
	Credential     bool         `json:"credential"`
	Authentication string       `json:"authentication,omitempty"`
	Name           string       `json:"name"`
	Method         string       `json:"method"`
	Path           string       `json:"path"`
	Permission     string       `json:"permission"`
	Summary        string       `json:"summary"`
	Group          string       `json:"group"`
	Protected      bool         `json:"protected"`
	Rule           EndpointRule `json:"rule"`
	Metrics        Traffic      `json:"metrics"`
}
type Traffic struct {
	Requests   int64   `json:"requests"`
	Failures   int64   `json:"failures"`
	Rejections int64   `json:"rejections"`
	Bytes      int64   `json:"bytes"`
	P95        int64   `json:"p95"`
	P99        int64   `json:"p99"`
	AverageMs  int64   `json:"averageMs"`
	Rate       float64 `json:"rate"`
}
type Endpoints struct {
	Offer      *ModuleOffer   `json:"offer,omitempty"`
	APIOrigins []string       `json:"apiOrigins,omitempty"`
	Items      []EndpointInfo `json:"items"`
	Modules    []ModuleInfo   `json:"modules"`
	Dropped    int64          `json:"dropped"`
}
type AccessLogQuery struct {
	Page
	RequestID string `json:"requestId,omitempty" in:"query" v:"max-length:128"`
	TraceID   string `json:"traceId,omitempty" in:"query" v:"max-length:64"`
	Operation string `json:"operation,omitempty" in:"query" v:"max-length:128"`
	Actor     string `json:"actor,omitempty" in:"query" v:"max-length:128"`
	Category  string `json:"category,omitempty" in:"query" v:"max-length:32"`
	From      int64  `json:"from,omitempty" in:"query" v:"min:0"`
	Until     int64  `json:"until,omitempty" in:"query" v:"min:0"`
}
type AccessLog struct {
	ID          string `json:"id"`
	RequestID   string `json:"requestId"`
	TraceID     string `json:"traceId"`
	Action      string `json:"action"`
	Method      string `json:"method"`
	Path        string `json:"path"`
	Actor       string `json:"actor"`
	Source      string `json:"source"`
	Status      int    `json:"status"`
	Elapsed     int64  `json:"elapsed"`
	Bytes       int64  `json:"bytes"`
	CreatedAt   int64  `json:"createdAt"`
	Error       string `json:"error"`
	Resolution  string `json:"resolution"`
	Received    int64  `json:"received,omitempty"`
	Application string `json:"application,omitempty"`
	Credential  string `json:"credential,omitempty"`
}
type AccessLogs struct {
	Items []AccessLog `json:"items"`
	Total int         `json:"total"`
}
type ResolveError struct {
	Note string `json:"note"`
}
