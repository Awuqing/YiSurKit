package protocol

type HandoverPair struct {
	Source string `json:"source" in:"query"`
	Target string `json:"target" in:"query"`
}
type HandoverGroup struct {
	Kind    string `json:"kind"`
	Count   int    `json:"count"`
	More    bool   `json:"more"`
	Blocked string `json:"blocked,omitempty"`
}
type HandoverPlan struct {
	SourceName string          `json:"sourceName"`
	TargetName string          `json:"targetName"`
	Disabled   bool            `json:"disabled"`
	Groups     []HandoverGroup `json:"groups"`
	Stamp      string          `json:"stamp"`
}
type HandoverInput struct {
	Source  string   `json:"source"`
	Target  string   `json:"target"`
	Kinds   []string `json:"kinds"`
	Stamp   string   `json:"stamp"`
	Disable bool     `json:"disable"`
	Reason  string   `json:"reason"`
}
type HandoverRecord struct {
	ID         string          `json:"id"`
	Actor      string          `json:"actor"`
	Source     string          `json:"source"`
	SourceName string          `json:"sourceName"`
	Target     string          `json:"target"`
	TargetName string          `json:"targetName"`
	Groups     []HandoverGroup `json:"groups"`
	Disabled   bool            `json:"disabled"`
	Reason     string          `json:"reason"`
	CreatedAt  int64           `json:"createdAt"`
}
type HandoverLog struct {
	Items []HandoverRecord `json:"items"`
	Total int              `json:"total"`
}
