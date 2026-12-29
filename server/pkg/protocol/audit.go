package protocol

// 只传递固定字段，不包含请求体、真实账号标识、原始地址或自由文本。
type AuditDifference struct {
	Field  string `json:"field"`
	Before string `json:"before"`
	After  string `json:"after"`
}
type AuditEvent struct {
	Sequence   int64             `json:"sequence"`
	CreatedAt  int64             `json:"createdAt"`
	Kind       string            `json:"kind"`
	Action     string            `json:"action"`
	Module     string            `json:"module"`
	Method     string            `json:"method"`
	Route      string            `json:"route"`
	Request    string            `json:"request"`
	Actor      string            `json:"actor"`
	Resource   string            `json:"resource"`
	Role       string            `json:"role"`
	Auth       string            `json:"auth"`
	Permission string            `json:"permission"`
	Extra      string            `json:"extra"`
	Scope      string            `json:"scope"`
	Units      string            `json:"units"`
	Client     string            `json:"client"`
	Source     string            `json:"source"`
	Status     int               `json:"status"`
	Elapsed    int64             `json:"elapsed"`
	Result     string            `json:"result"`
	Reason     string            `json:"reason"`
	Changes    []AuditDifference `json:"changes"`
	Paging     string            `json:"paging,omitempty"`
	Stack      []string          `json:"stack,omitempty"`
}
type AuditFilter struct {
	From    int64  `json:"from,omitempty" in:"query" v:"min:0"`
	Until   int64  `json:"until,omitempty" in:"query" v:"min:0"`
	Kind    string `json:"kind,omitempty" in:"query" v:"max-length:24"`
	Result  string `json:"result,omitempty" in:"query" v:"max-length:24"`
	Action  string `json:"action,omitempty" in:"query" v:"max-length:96"`
	Actor   string `json:"actor,omitempty" in:"query" v:"max-length:128"`
	Request string `json:"request,omitempty" in:"query" v:"max-length:128"`
}
type AuditEventQuery struct {
	Page
	AuditFilter
}
type AuditEvents struct {
	Items []AuditEvent `json:"items"`
	Total int          `json:"total"`
}
type AuditPlan struct {
	Enabled    bool  `json:"enabled"`
	RetainDays int   `json:"retainDays"`
	Revision   int64 `json:"revision"`
}
type AuditCheckpoint struct {
	Sequence int64  `json:"sequence"`
	Proof    string `json:"proof"`
}
type AuditStatus struct {
	Plan        AuditPlan       `json:"plan"`
	Latest      AuditCheckpoint `json:"latest"`
	Archived    int64           `json:"archived"`
	Expired     int             `json:"expired"`
	Dropped     int64           `json:"dropped"`
	NextAt      int64           `json:"nextAt"`
	SeparateKey bool            `json:"separateKey"`
}
type AuditVerification struct {
	Valid    bool            `json:"valid"`
	Checked  int64           `json:"checked"`
	Archives int64           `json:"archives"`
	Reason   string          `json:"reason"`
	Latest   AuditCheckpoint `json:"latest"`
}
type AuditArchive struct {
	ID        string `json:"id"`
	First     int64  `json:"first"`
	Last      int64  `json:"last"`
	CreatedAt int64  `json:"createdAt"`
	ExpiresAt int64  `json:"expiresAt"`
	Digest    string `json:"digest"`
	Signature string `json:"signature"`
}
type AuditArchives struct {
	Items []AuditArchive `json:"items"`
	Total int            `json:"total"`
}
type AuditDownload struct {
	Name    string `json:"name"`
	Digest  string `json:"digest"`
	Content string `json:"content"`
}
