package protocol

// 维护接口只返回运行状态和统计。目录、连接串、密钥、文件名和业务内容不进入协议。
type BackupPlan struct {
	Enabled    bool  `json:"enabled"`
	Hours      int   `json:"hours"`
	RetainDays int   `json:"retainDays"`
	NextAt     int64 `json:"nextAt"`
	Revision   int64 `json:"revision"`
}
type MigrationStatus struct {
	Module    string `json:"module"`
	Version   int    `json:"version"`
	AppliedAt int64  `json:"appliedAt"`
	Complete  bool   `json:"complete"`
}
type MaintenanceInfo struct {
	Ready      bool              `json:"ready"`
	DrillReady bool              `json:"drillReady"`
	Alerts     bool              `json:"alerts"`
	Driver     string            `json:"driver"`
	Version    string            `json:"version"`
	GoVersion  string            `json:"goVersion"`
	Revision   string            `json:"revision"`
	BuildTime  string            `json:"buildTime"`
	StartedAt  int64             `json:"startedAt"`
	Expired    int               `json:"expired"`
	Plan       BackupPlan        `json:"plan"`
	History    []MigrationStatus `json:"history"`
}
type BackupRun struct {
	ID        string `json:"id"`
	Snapshot  string `json:"snapshot"`
	Kind      string `json:"kind"`
	Scheduled bool   `json:"scheduled"`
	State     string `json:"state"`
	Reason    string `json:"reason"`
	CreatedAt int64  `json:"createdAt"`
	StartedAt int64  `json:"startedAt"`
	EndedAt   int64  `json:"endedAt"`
	ExpiresAt int64  `json:"expiresAt"`
	Bytes     int64  `json:"bytes"`
	Digest    string `json:"digest"`
	Tables    int    `json:"tables"`
	Records   int64  `json:"records"`
	Files     int    `json:"files"`
	FileBytes int64  `json:"fileBytes"`
}
type BackupRuns struct {
	Items []BackupRun `json:"items"`
	Total int         `json:"total"`
}
type BackupDrill struct {
	Confirm string `json:"confirm"`
}
