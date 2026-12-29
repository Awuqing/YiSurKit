package protocol

type EventField struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description"`
}
type EventJob struct {
	Key      string  `json:"key"`
	Event    string  `json:"event"`
	Version  int     `json:"version"`
	Spec     JobSpec `json:"spec"`
	Enabled  bool    `json:"enabled"`
	Revision int64   `json:"revision"`
}
type EventAttempt struct {
	ID         string `json:"id"`
	Number     int    `json:"number"`
	Result     string `json:"result"`
	Status     int    `json:"status"`
	DurationMs int64  `json:"durationMs"`
	CreatedAt  int64  `json:"createdAt"`
	JobID      string `json:"jobId,omitempty"`
}
type EventAttempts struct {
	Items []EventAttempt `json:"items"`
	Total int            `json:"total"`
}
type EventMetadata struct {
	Source    string   `json:"source"`
	Name      string   `json:"name"`
	Title     string   `json:"title"`
	Version   int      `json:"version"`
	Consumers []string `json:"consumers"`
}
type Hook struct {
	Event    string `json:"event"`
	Target   string `json:"target"`
	Enabled  bool   `json:"enabled"`
	Revision int64  `json:"revision"`
}
type EventDirectory struct {
	Fields        []EventField    `json:"fields"`
	JobsEnabled   bool            `json:"jobsEnabled"`
	Jobs          []EventJob      `json:"jobs"`
	Items         []EventMetadata `json:"items"`
	Targets       []string        `json:"targets"`
	Subscriptions []Hook          `json:"subscriptions"`
}
type EventSearch struct {
	EventID  string `json:"eventId,omitempty" in:"query"`
	Resource string `json:"resource,omitempty" in:"query"`
	Consumer string `json:"consumer,omitempty" in:"query"`
	Source   string `json:"source,omitempty" in:"query"`
	Page
	Event     string `json:"event,omitempty" in:"query"`
	State     string `json:"state,omitempty" in:"query" v:"in:pending,sent,dead,skipped,recorded"`
	RequestID string `json:"requestId,omitempty" in:"query"`
}
type EventRecord struct {
	Source    string `json:"source"`
	TraceID   string `json:"traceId,omitempty"`
	ReadyAt   int64  `json:"readyAt,omitempty"`
	Revision  int64  `json:"revision,omitempty"`
	ID        string `json:"id"`
	EventID   string `json:"eventId"`
	Event     string `json:"event"`
	Version   int    `json:"version"`
	RequestID string `json:"requestId"`
	Resource  string `json:"resource"`
	Consumer  string `json:"consumer"`
	State     string `json:"state"`
	Attempts  int    `json:"attempts"`
	Status    int    `json:"status"`
	CreatedAt int64  `json:"createdAt"`
	LastAt    int64  `json:"lastAt"`
}
type EventRecords struct {
	Items []EventRecord `json:"items"`
	Total int           `json:"total"`
}
