package protocol

type AuditFilesQuery struct {
	Page
	From  int64  `json:"from,omitempty" in:"query" v:"min:0"`
	Until int64  `json:"until,omitempty" in:"query" v:"min:0"`
	Name  string `json:"name,omitempty" in:"query" v:"max-length:80"`
}
type AuditLogFile struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	CreatedAt int64  `json:"createdAt"`
	ExpiresAt int64  `json:"expiresAt"`
	Digest    string `json:"digest"`
	Lines     int64  `json:"lines"`
	State     string `json:"state"`
	Expired   bool   `json:"expired"`
}
type AuditLogFiles struct {
	Items     []AuditLogFile `json:"items"`
	Total     int            `json:"total"`
	Mirroring bool           `json:"mirroring"`
}
type AuditLogQuery struct {
	Level string `json:"level,omitempty" in:"query" v:"max-length:8"`
	Word  string `json:"word,omitempty" in:"query" v:"max-length:96"`
}
type AuditLogCleanup struct {
	Digest string `json:"digest" v:"max-length:64"`
}
