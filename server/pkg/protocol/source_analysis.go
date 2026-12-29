package protocol

type SequenceRule struct {
	Issued   bool   `json:"issued,omitempty"`
	Key      string `json:"key"`
	Name     string `json:"name"`
	Prefix   string `json:"prefix"`
	WithDate bool   `json:"withDate"`
	Width    int    `json:"width"`
	Enabled  bool   `json:"enabled"`
	Revision int64  `json:"revision"`
}
type SequenceRules struct {
	Items []SequenceRule `json:"items"`
	Total int            `json:"total"`
}
type SequenceValue struct {
	Number string `json:"number"`
}

type SourceTrendQuery struct {
	Page
	Dataset   string `json:"dataset,omitempty" in:"query" v:"max-length:40"`
	Days      int    `json:"days,omitempty" in:"query" d:"7" v:"between:1,90"`
	Threshold int    `json:"threshold,omitempty" in:"query" d:"500" v:"between:1,60000"`
}
type SourceTrendPoint struct {
	Start   int64 `json:"start"`
	Calls   int64 `json:"calls"`
	Hits    int64 `json:"hits"`
	Failed  int64 `json:"failed"`
	Slow    int64 `json:"slow"`
	TotalMs int64 `json:"totalMs"`
	MaxMs   int64 `json:"maxMs"`
}
type SlowCall struct {
	Operation  string `json:"operation"`
	Started    int64  `json:"started"`
	DurationMs int64  `json:"durationMs"`
	Failed     bool   `json:"failed"`
}
type SourceTrends struct {
	Points          []SourceTrendPoint `json:"points"`
	Slow            []SourceRun        `json:"slow"`
	Total           int                `json:"total"`
	System          []SlowCall         `json:"system"`
	Errors          int64              `json:"errors"`
	ConnectionsLost int64              `json:"connectionsLost"`
}
