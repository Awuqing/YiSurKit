package protocol

type MonitorMetric struct {
	Key       string  `json:"key"`
	Group     string  `json:"group"`
	Label     string  `json:"label"`
	Unit      string  `json:"unit"`
	Value     float64 `json:"value"`
	Available bool    `json:"available"`
}

type MetricQuery struct {
	Metric string `json:"metric" in:"query" v:"max-length:64"`
}
type MetricPoint struct {
	At        int64   `json:"at"`
	Value     float64 `json:"value"`
	Available bool    `json:"available"`
}
type MetricHistory struct {
	Node   string        `json:"node"`
	Metric string        `json:"metric"`
	Items  []MetricPoint `json:"items"`
}
type MonitorHealth struct {
	Key       string `json:"key"`
	State     string `json:"state"`
	LatencyMs int64  `json:"latencyMs"`
}

type MonitorNode struct {
	ID        string `json:"id"`
	Version   string `json:"version"`
	Config    string `json:"config"`
	StartedAt int64  `json:"startedAt"`
	LastSeen  int64  `json:"lastSeen"`
	Online    bool   `json:"online"`
	Current   bool   `json:"current"`
	Drift     bool   `json:"drift"`
}

type ConnectionStats struct {
	Kind           string `json:"kind"`
	Open           int64  `json:"open"`
	Accepted       int64  `json:"accepted"`
	Reconnected    int64  `json:"reconnected"`
	LongestSeconds int64  `json:"longestSeconds"`
	AverageSeconds int64  `json:"averageSeconds"`
	Completed      int64  `json:"completed"`
	Interrupted    int64  `json:"interrupted"`
	TimedOut       int64  `json:"timedOut"`
	Failed         int64  `json:"failed"`
}

type RankedAPI struct {
	Operation string  `json:"operation"`
	Traffic   Traffic `json:"traffic"`
}

type MonitorSnapshot struct {
	At      int64             `json:"at"`
	Node    MonitorNode       `json:"node"`
	Metrics []MonitorMetric   `json:"metrics"`
	Checks  []MonitorHealth   `json:"checks"`
	Streams []ConnectionStats `json:"streams"`
	Routes  []RankedAPI       `json:"routes"`
}

type MonitorOverview struct {
	Snapshot       MonitorSnapshot `json:"snapshot"`
	Nodes          []MonitorNode   `json:"nodes"`
	Channels       []string        `json:"channels"`
	MetricsEnabled bool            `json:"metricsEnabled"`
	TraceExport    bool            `json:"traceExport"`
}

type TraceEntry struct {
	Kind       string `json:"kind,omitempty"`
	Instance   string `json:"instance,omitempty"`
	TraceID    string `json:"traceId"`
	SpanID     string `json:"spanId"`
	ParentID   string `json:"parentId"`
	Operation  string `json:"operation"`
	Status     int    `json:"status"`
	StartedMs  int64  `json:"startedMs"`
	DurationMs int64  `json:"durationMs"`
}

type TraceLookup struct {
	TraceID string `json:"traceId" in:"query" v:"max-length:32"`
}

type TraceEntries struct {
	Items []TraceEntry `json:"items"`
}

type DiagnosticError struct {
	Operation string `json:"operation"`
	Status    int    `json:"status"`
	Count     int64  `json:"count"`
	LastAt    int64  `json:"lastAt"`
}

type Diagnostics struct {
	At        int64             `json:"at"`
	Version   string            `json:"version"`
	GoVersion string            `json:"goVersion"`
	Platform  string            `json:"platform"`
	Metrics   []MonitorMetric   `json:"metrics"`
	Checks    []MonitorHealth   `json:"checks"`
	Errors    []DiagnosticError `json:"errors"`
}

type AlertRule struct {
	Key        string   `json:"key"`
	Name       string   `json:"name"`
	Metric     string   `json:"metric"`
	Compare    string   `json:"compare"`
	Threshold  float64  `json:"threshold"`
	Seconds    int64    `json:"seconds"`
	Level      string   `json:"level"`
	Enabled    bool     `json:"enabled"`
	Channels   []string `json:"channels"`
	Recipients []string `json:"recipients"`
	Revision   int64    `json:"revision"`
}

type AlertMute struct {
	Key      string `json:"key"`
	Rule     string `json:"rule"`
	From     int64  `json:"from"`
	Until    int64  `json:"until"`
	Reason   string `json:"reason"`
	Revision int64  `json:"revision"`
}

type AlertSettings struct {
	Rules []AlertRule `json:"rules"`
	Mutes []AlertMute `json:"mutes"`
}

type AlertEvent struct {
	RecoveryDelivery string  `json:"recoveryDelivery,omitempty"`
	RecoveryValue    float64 `json:"recoveryValue,omitempty"`
	ID               string  `json:"id"`
	Node             string  `json:"node"`
	Rule             string  `json:"rule"`
	Name             string  `json:"name"`
	Metric           string  `json:"metric"`
	Level            string  `json:"level"`
	Value            float64 `json:"value"`
	Compare          string  `json:"compare"`
	Threshold        float64 `json:"threshold"`
	StartedAt        int64   `json:"startedAt"`
	FiredAt          int64   `json:"firedAt"`
	AcknowledgedAt   int64   `json:"acknowledgedAt"`
	RecoveredAt      int64   `json:"recoveredAt"`
	ClosedAt         int64   `json:"closedAt"`
	State            string  `json:"state"`
	Delivery         string  `json:"delivery"`
	Revision         int64   `json:"revision"`
}

type AlertEvents struct {
	Items []AlertEvent `json:"items"`
	Total int          `json:"total"`
}

type AlertAction struct {
	Action   string `json:"action"`
	Note     string `json:"note"`
	Revision int64  `json:"revision"`
}

type AlertIncident struct {
	ID         string `json:"id"`
	EventID    string `json:"eventId"`
	Title      string `json:"title"`
	OwnerID    string `json:"ownerId"`
	State      string `json:"state"`
	Progress   string `json:"progress"`
	Resolution string `json:"resolution"`
	Review     string `json:"review"`
	CreatedAt  int64  `json:"createdAt"`
	UpdatedAt  int64  `json:"updatedAt"`
	Revision   int64  `json:"revision"`
}

type AlertIncidents struct {
	Items []AlertIncident `json:"items"`
	Total int             `json:"total"`
}

type AlertHistoryItem struct {
	Action string `json:"action"`
	Actor  string `json:"actor"`
	Note   string `json:"note"`
	At     int64  `json:"at"`
}

type AlertHistory struct {
	Items []AlertHistoryItem `json:"items"`
}

type AlertRecipient struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type AlertRecipients struct {
	Items []AlertRecipient `json:"items"`
	Total int              `json:"total"`
}

type IncidentSearch struct {
	Page
	ID      string `json:"id,omitempty" in:"query" v:"max-length:64"`
	State   string `json:"state,omitempty" in:"query" v:"in:open,investigating,resolved,reviewed"`
	EventID string `json:"eventId,omitempty" in:"query" v:"max-length:64"`
	OwnerID string `json:"ownerId,omitempty" in:"query" v:"max-length:128"`
}
type AlertSearch struct {
	Page
	ID    string `json:"id,omitempty" in:"query" v:"max-length:64"`
	Level string `json:"level,omitempty" in:"query" v:"in:info,warning,critical"`
	Node  string `json:"node,omitempty" in:"query" v:"max-length:96"`
	State string `json:"state,omitempty" in:"query" v:"max-length:32"`
	Rule  string `json:"rule,omitempty" in:"query" v:"max-length:64"`
}
type RecipientSearch struct {
	Page
	Name string `json:"name,omitempty" in:"query" v:"max-length:64"`
}
