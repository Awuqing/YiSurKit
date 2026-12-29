package protocol

// ExchangeColumn 的 Header 是导入源列名或导出列标题。禁止传入表达式。
type ExchangeColumn struct {
	Key       string `json:"key"`
	Header    string `json:"header"`
	Transform string `json:"transform,omitempty"`
}
type ExchangeField struct {
	Key        string   `json:"key"`
	Label      string   `json:"label"`
	Import     bool     `json:"import"`
	Required   bool     `json:"required"`
	Transforms []string `json:"transforms"`
}
type ExchangePlan struct {
	Resource string           `json:"resource"`
	Format   string           `json:"format"`
	Columns  []ExchangeColumn `json:"columns"`
	Keyword  string           `json:"keyword,omitempty"`
	Unit     string           `json:"unit,omitempty"`
	Status   string           `json:"status,omitempty"`
	Sort     string           `json:"sort,omitempty"`
	Desc     bool             `json:"desc,omitempty"`
}
type ExchangeLayout struct {
	Key      string       `json:"key"`
	Name     string       `json:"name"`
	Plan     ExchangePlan `json:"plan"`
	Revision int64        `json:"revision"`
}
type ExchangeCatalog struct {
	Users    []ExchangeField     `json:"users"`
	Units    []ExchangeField     `json:"units"`
	Layouts  []ExchangeLayout    `json:"layouts"`
	Policies []ExchangeRetention `json:"policies"`
}
type ExchangeSample struct {
	Resource string `json:"resource"`
	Format   string `json:"format"`
}
type ExchangePreview struct {
	SQL string `json:"sql"`
}
type ExchangeRequest struct {
	Kind   string       `json:"kind"`
	Plan   ExchangePlan `json:"plan"`
	Size   int64        `json:"size,omitempty"`
	Digest string       `json:"digest,omitempty"`
	Hours  int          `json:"hours,omitempty"`
}
type ExchangePart struct {
	Index int    `json:"index"`
	Data  []byte `json:"data"`
}
type ExchangePartRequest struct {
	Index int `json:"index,omitempty" in:"query" v:"min:0"`
}
type ExchangeHeaders struct {
	Headers []string `json:"headers"`
	Rows    int      `json:"rows"`
}
type ExchangeSubmit struct {
	Columns   []ExchangeColumn `json:"columns"`
	Duplicate string           `json:"duplicate"`
	CheckOnly bool             `json:"checkOnly,omitempty"`
}
type ExchangeJob struct {
	ID           string `json:"id"`
	Actor        string `json:"actor"`
	Kind         string `json:"kind"`
	Resource     string `json:"resource"`
	Format       string `json:"format"`
	State        string `json:"state"`
	View         string `json:"view"`
	CheckOnly    bool   `json:"checkOnly"`
	CreatedAt    int64  `json:"createdAt"`
	StartedAt    int64  `json:"startedAt,omitempty"`
	EndedAt      int64  `json:"endedAt,omitempty"`
	ExpiresAt    int64  `json:"expiresAt,omitempty"`
	Rows         int    `json:"rows"`
	Done         int    `json:"done"`
	Skipped      int    `json:"skipped"`
	Errors       int    `json:"errors"`
	Failure      string `json:"failure,omitempty"`
	ResultSize   int64  `json:"resultSize,omitempty"`
	ResultDigest string `json:"resultDigest,omitempty"`
	Revision     int64  `json:"revision"`
}
type ExchangeQuery struct {
	Page
	View     string `json:"view,omitempty" in:"query" v:"max-length:16"`
	Resource string `json:"resource,omitempty" in:"query" v:"max-length:16"`
	Kind     string `json:"kind,omitempty" in:"query" v:"max-length:16"`
	State    string `json:"state,omitempty" in:"query" v:"max-length:16"`
	From     int64  `json:"from,omitempty" in:"query" v:"min:0"`
	To       int64  `json:"to,omitempty" in:"query" v:"min:0"`
}
type ExchangeJobs struct {
	Items []ExchangeJob `json:"items"`
	Total int           `json:"total"`
}
type ExchangeAction struct {
	Action   string `json:"action"`
	Revision int64  `json:"revision"`
}
type ExchangeRetention struct {
	Kind        string `json:"kind"`
	Resource    string `json:"resource"`
	State       string `json:"state"`
	ArchiveDays int    `json:"archiveDays"`
	TrashDays   int    `json:"trashDays"`
	PurgeDays   int    `json:"purgeDays"`
	Revision    int64  `json:"revision"`
}
type ExchangeHistoryQuery struct {
	Page
	Job    string `json:"job,omitempty" in:"query" v:"max-length:64"`
	Target string `json:"target,omitempty" in:"query" v:"max-length:128"`
}
type ExchangeEvent struct {
	ID        string   `json:"id"`
	Job       string   `json:"job"`
	Actor     string   `json:"actor"`
	Action    string   `json:"action"`
	Target    string   `json:"target"`
	Before    string   `json:"before"`
	After     string   `json:"after"`
	Fields    []string `json:"fields"`
	CreatedAt int64    `json:"createdAt"`
}
type ExchangeHistory struct {
	Items []ExchangeEvent `json:"items"`
	Total int             `json:"total"`
}

// 错误报告中的值依次对应 Columns，不包含未参与导入的原始列。
type ExchangeIssue struct {
	Line   int      `json:"line"`
	Reason string   `json:"reason"`
	Values []string `json:"values"`
}
type ExchangeIssues struct {
	Resource  string           `json:"resource"`
	Duplicate string           `json:"duplicate"`
	Columns   []ExchangeColumn `json:"columns"`
	Items     []ExchangeIssue  `json:"items"`
	Total     int              `json:"total"`
}
