package protocol

type InboxQuery struct {
	Page
	Kind     string `json:"kind,omitempty" in:"query" v:"max-length:64"`
	Word     string `json:"word,omitempty" in:"query" v:"max-length:128"`
	Unread   bool   `json:"unread,omitempty" in:"query"`
	Archived bool   `json:"archived,omitempty" in:"query"`
}
type Notice struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Subject     string `json:"subject"`
	Body        string `json:"body"`
	Target      string `json:"target"`
	Priority    int    `json:"priority"`
	Pinned      bool   `json:"pinned"`
	Confirm     bool   `json:"confirm"`
	ExpiresAt   int64  `json:"expiresAt,omitempty"`
	CreatedAt   int64  `json:"createdAt"`
	ReadAt      int64  `json:"readAt"`
	ConfirmedAt int64  `json:"confirmedAt"`
}
type Notices struct {
	Items []Notice `json:"items"`
	Total int      `json:"total"`
}
type NoticeCount struct {
	PolicyVersion string `json:"policyVersion,omitempty"`
	Unread        int    `json:"unread"`
}
type NoticeAction struct {
	Action string   `json:"action"`
	IDs    []string `json:"ids,omitempty"`
}
