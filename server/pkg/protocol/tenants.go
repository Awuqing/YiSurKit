package protocol

// TenantLimits 使用字节和每天 UTC 零点重置的调用次数。0 表示不限。
type TenantLimits struct {
	Users         int64 `json:"users"`
	Storage       int64 `json:"storage"`
	DailyRequests int64 `json:"dailyRequests"`
	Concurrency   int   `json:"concurrency"`
	Jobs          int   `json:"jobs"`
}
type TenantPlan struct {
	Key      string       `json:"key"`
	Name     string       `json:"name"`
	Modules  []string     `json:"modules"`
	Limits   TenantLimits `json:"limits"`
	Enabled  bool         `json:"enabled"`
	Revision int64        `json:"revision"`
}
type TenantPlans struct {
	Items   []TenantPlan `json:"items"`
	Modules []ModuleInfo `json:"modules"`
}
type TenantChange struct {
	Key        string       `json:"key"`
	Name       string       `json:"name"`
	AdminPhone string       `json:"adminPhone,omitempty"`
	Driver     string       `json:"driver"`
	State      string       `json:"state"`
	Plan       string       `json:"plan"`
	Limits     TenantLimits `json:"limits"`
	Modules    []string     `json:"modules"`
	ExpiresAt  int64        `json:"expiresAt"`
	Revision   int64        `json:"revision"`
}
type Tenant struct {
	Key       string       `json:"key"`
	Name      string       `json:"name"`
	Admin     string       `json:"admin"`
	Driver    string       `json:"driver"`
	State     string       `json:"state"`
	Plan      string       `json:"plan"`
	Limits    TenantLimits `json:"limits"`
	Modules   []string     `json:"modules"`
	ExpiresAt int64        `json:"expiresAt"`
	CreatedAt int64        `json:"createdAt"`
	Revision  int64        `json:"revision"`
	Requests  int64        `json:"requests"`
}
type Tenants struct {
	Items []Tenant `json:"items"`
	Total int      `json:"total"`
}
type TenantUsage struct {
	Users    int64 `json:"users"`
	Storage  int64 `json:"storage"`
	Requests int64 `json:"requests"`
	Logins   int64 `json:"logins"`
	Tasks    int64 `json:"tasks"`
}
type TenantSnapshot struct {
	ID        string `json:"id"`
	Tenant    string `json:"tenant"`
	CreatedAt int64  `json:"createdAt"`
	Bytes     int64  `json:"bytes"`
	Digest    string `json:"digest"`
	Driver    string `json:"driver"`
}
type TenantSnapshots struct {
	Items []TenantSnapshot `json:"items"`
}
type RestoreSnapshot struct {
	Revision int64  `json:"revision"`
	Confirm  string `json:"confirm"`
	Target   string `json:"target,omitempty"`
}
