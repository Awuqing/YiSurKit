package protocol

type CallLimitInput struct {
	ID        string `json:"id,omitempty"`
	Scope     string `json:"scope" dc:"global、ip、user、credential、application"`
	Target    string `json:"target"`
	Operation string `json:"operation"`
	PerMinute int64  `json:"perMinute"`
	PerDay    int64  `json:"perDay"`
	Revision  int64  `json:"revision"`
}
type CallLimit struct {
	CallLimitInput
	Name       string `json:"name"`
	MinuteUsed int64  `json:"minuteUsed"`
	DayUsed    int64  `json:"dayUsed"`
}
type CallLimits struct {
	Items  []CallLimit `json:"items"`
	Total  int         `json:"total"`
	Scopes []string    `json:"scopes"`
}
type CallTargetQuery struct {
	Scope   string `json:"scope" in:"query" v:"in:credential,application"`
	Keyword string `json:"keyword,omitempty" in:"query" v:"max-length:96"`
}
type CallTarget struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type CallTargets struct {
	Items []CallTarget `json:"items"`
}
type UsageQuery struct {
	Scope     string `json:"scope,omitempty" in:"query" v:"in:global,ip,user,credential,application"`
	Target    string `json:"target,omitempty" in:"query" v:"max-length:128"`
	Operation string `json:"operation,omitempty" in:"query" v:"max-length:128"`
	Days      int    `json:"days,omitempty" in:"query" d:"1" v:"between:1,90"`
}
type RouteUsage struct {
	Operation string `json:"operation"`
	Requests  int64  `json:"requests"`
	Success   int64  `json:"success"`
	Rejected  int64  `json:"rejected"`
	Elapsed   int64  `json:"elapsed"`
	Received  int64  `json:"received"`
	Sent      int64  `json:"sent"`
	Last      int64  `json:"last"`
}
type AccessUsage struct {
	Items   []RouteUsage `json:"items"`
	From    int64        `json:"from"`
	Until   int64        `json:"until"`
	Dropped int64        `json:"dropped"`
}
