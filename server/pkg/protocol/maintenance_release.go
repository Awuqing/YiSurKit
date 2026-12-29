package protocol

type ReleaseTarget struct {
	Version string `json:"version"`
}
type ReleaseEvent struct {
	ID        string `json:"id"`
	Sequence  int64  `json:"sequence"`
	Kind      string `json:"kind"`
	Previous  string `json:"previous"`
	Version   string `json:"version"`
	Revision  string `json:"revision"`
	CreatedAt int64  `json:"createdAt"`
	Snapshot  string `json:"snapshot"`
	State     string `json:"state"`
	Reason    string `json:"reason"`
	CheckID   string `json:"checkId"`
}
type ReleaseEvents struct {
	Items []ReleaseEvent `json:"items"`
	Total int            `json:"total"`
}

type MaintenanceCleanup struct {
	Before     int64  `json:"before"`
	Sessions   int    `json:"sessions"`
	Challenges int    `json:"challenges"`
	Tickets    int    `json:"tickets"`
	Runs       int    `json:"runs"`
	Proof      string `json:"proof"`
}
type MaintenanceSweep struct {
	ID         string `json:"id"`
	CreatedAt  int64  `json:"createdAt"`
	Before     int64  `json:"before"`
	Pruned     int    `json:"pruned"`
	Runs       int    `json:"runs"`
	RestoredAt int64  `json:"restoredAt"`
}
type MaintenanceSweeps struct {
	Items []MaintenanceSweep `json:"items"`
	Total int                `json:"total"`
}
