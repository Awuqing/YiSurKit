package protocol

type NotifyChannel struct {
	Channel   string `json:"channel"`
	Route     string `json:"route"`
	Transport string `json:"transport"`
	Backup    bool   `json:"backup"`
	Receipt   bool   `json:"receipt"`
	Vendor    string `json:"vendor,omitempty"`
}
type NotifyChannels struct {
	Items []NotifyChannel `json:"items"`
}
type SMSMapping struct {
	Route      string `json:"route"`
	Template   string `json:"template"`
	Version    int    `json:"version"`
	Vendor     string `json:"vendor"`
	Signature  string `json:"signature"`
	ProviderID string `json:"providerId"`
	Enabled    bool   `json:"enabled"`
	Revision   int64  `json:"revision"`
	UpdatedAt  int64  `json:"updatedAt"`
}
type SMSMappings struct {
	Items []SMSMapping `json:"items"`
	Total int          `json:"total"`
}
type NoticeCatalogQuery struct {
	Page
	Word string `json:"word,omitempty" in:"query" v:"max-length:80"`
}
