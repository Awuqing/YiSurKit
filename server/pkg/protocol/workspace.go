package protocol

type ArticleQuery struct {
	Page
	Mine      bool   `json:"mine,omitempty" in:"query"`
	Editorial bool   `json:"editorial,omitempty" in:"query"`
	Keyword   string `json:"keyword,omitempty" in:"query" v:"max-length:100"`
	Category  string `json:"category,omitempty" in:"query" v:"max-length:64"`
	State     string `json:"state,omitempty" in:"query" v:"max-length:32"`
}
type Article struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Category   string `json:"category"`
	Body       string `json:"body"`
	Summary    string `json:"summary"`
	Author     string `json:"author"`
	AuthorName string `json:"authorName"`
	State      string `json:"state"`
	Revision   int64  `json:"revision"`
	Published  int64  `json:"published"`
	Starts     int64  `json:"starts"`
	Ends       int64  `json:"ends"`
	Pinned     bool   `json:"pinned"`
	UpdatedAt  int64  `json:"updatedAt"`
}
type Articles struct {
	Items []Article `json:"items"`
	Total int       `json:"total"`
}
type ArticleChange struct {
	ID       string `json:"id,omitempty"`
	Title    string `json:"title"`
	Category string `json:"category"`
	Summary  string `json:"summary"`
	Body     string `json:"body"`
	Action   string `json:"action"`
	Pinned   bool   `json:"pinned"`
	Starts   int64  `json:"starts"`
	Ends     int64  `json:"ends"`
	Revision int64  `json:"revision"`
}
type ArticleVersion struct {
	Revision int64  `json:"revision"`
	Editor   string `json:"editor"`
	Action   string `json:"action"`
	Title    string `json:"title"`
	Time     int64  `json:"time"`
}
type ArticleVersions struct {
	Items []ArticleVersion `json:"items"`
	Total int              `json:"total"`
}
type ArticleRestore struct {
	Revision int64 `json:"revision"`
	Version  int64 `json:"version"`
}
type ArticlePublication struct {
	Action   string `json:"action"`
	Pinned   bool   `json:"pinned"`
	Starts   int64  `json:"starts"`
	Ends     int64  `json:"ends"`
	Revision int64  `json:"revision"`
}
type ArticleRead struct {
	Editorial bool `json:"editorial,omitempty" in:"query"`
}
type TicketQuery struct {
	Page
	Keyword string `json:"keyword,omitempty" in:"query" v:"max-length:100"`
	State   string `json:"state,omitempty" in:"query" v:"max-length:32"`
	View    string `json:"view,omitempty" in:"query" v:"in:mine,assigned,all,unassigned,overdue"`
}
type Ticket struct {
	ID        string `json:"id"`
	Owner     string `json:"owner"`
	OwnerName string `json:"ownerName"`
	Agent     string `json:"agent"`
	AgentName string `json:"agentName"`
	Subject   string `json:"subject"`
	Category  string `json:"category"`
	State     string `json:"state"`
	Priority  int    `json:"priority"`
	Due       int64  `json:"due"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
	Revision  int64  `json:"revision"`
}
type TicketEntry struct {
	Revision  int64  `json:"revision"`
	Actor     string `json:"actor"`
	ActorName string `json:"actorName"`
	Action    string `json:"action"`
	Body      string `json:"body"`
	FileID    string `json:"fileId"`
	Filename  string `json:"filename"`
	Time      int64  `json:"time"`
}
type TicketDetail struct {
	Ticket  Ticket        `json:"ticket"`
	History []TicketEntry `json:"history"`
}
type Tickets struct {
	Items []Ticket `json:"items"`
	Total int      `json:"total"`
}
type OpenTicket struct {
	Subject  string `json:"subject"`
	Category string `json:"category"`
	Priority int    `json:"priority"`
	Body     string `json:"body"`
	FileID   string `json:"fileId,omitempty"`
}
type TicketAction struct {
	Action   string `json:"action"`
	Agent    string `json:"agent,omitempty"`
	Due      int64  `json:"due,omitempty"`
	Body     string `json:"body,omitempty"`
	FileID   string `json:"fileId,omitempty"`
	Revision int64  `json:"revision"`
}
