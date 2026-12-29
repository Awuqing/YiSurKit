package protocol

// 归档内容按创建时的保留期保存，调整规则只影响之后的归档。
type RetentionRule struct {
	Kind      string `json:"kind"`
	Automatic bool   `json:"automatic"`
	AgeDays   int    `json:"ageDays"`
	KeepDays  int    `json:"keepDays"`
	Revision  int64  `json:"revision"`
}
type RetentionStatus struct {
	RetentionRule
	Available bool   `json:"available"`
	LastRun   int64  `json:"lastRun"`
	LastState string `json:"lastState"`
	NextRun   int64  `json:"nextRun"`
}
type RetentionRules struct {
	HasArchives bool              `json:"hasArchives,omitempty"`
	Items       []RetentionStatus `json:"items"`
}

type ArchiveRange struct {
	Kind  string `json:"kind"`
	From  int64  `json:"from"`
	Until int64  `json:"until"`
}
type ArchiveCandidate struct {
	ObjectID string `json:"objectId"`
	Title    string `json:"title"`
	Updated  int64  `json:"updated"`
	Revision int64  `json:"revision"`
}
type ArchivePreview struct {
	Items []ArchiveCandidate `json:"items"`
	More  bool               `json:"more"`
	Proof string             `json:"proof"`
}
type ArchiveSelection struct {
	ArchiveRange
	Proof string `json:"proof"`
}
type ArchiveResult struct {
	Count int  `json:"count"`
	More  bool `json:"more"`
}
type BusinessArchiveQuery struct {
	Page
	Kind     string `json:"kind,omitempty" in:"query" v:"in:ticket,article"`
	ObjectID string `json:"objectId,omitempty" in:"query" v:"max-length:64"`
}
type BusinessRecord struct {
	Title    string `json:"title,omitempty"`
	ID       string `json:"id"`
	ObjectID string `json:"objectId"`
	Kind     string `json:"kind"`
	Revision int64  `json:"revision"`
	Updated  int64  `json:"updated"`
	Captured int64  `json:"captured"`
	Expires  int64  `json:"expires"`
}
type BusinessArchiveList struct {
	Items []BusinessRecord `json:"items"`
	Total int              `json:"total"`
}
type ArchiveEntry struct {
	Revision   int64  `json:"revision"`
	Actor      string `json:"actor"`
	ActorName  string `json:"actorName,omitempty"`
	Action     string `json:"action"`
	At         int64  `json:"at"`
	Text       string `json:"text"`
	Title      string `json:"title,omitempty"`
	Category   string `json:"category,omitempty"`
	Summary    string `json:"summary,omitempty"`
	File       string `json:"file,omitempty"`
	FileDigest string `json:"fileDigest,omitempty"`
}
type BusinessSnapshot struct {
	Record   BusinessRecord `json:"record"`
	Title    string         `json:"title"`
	State    string         `json:"state"`
	Owner    string         `json:"owner"`
	Category string         `json:"category"`
	Entries  []ArchiveEntry `json:"entries"`
}
