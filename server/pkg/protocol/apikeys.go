package protocol

type ServiceAccount struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Role     string `json:"role"`
	Unit     string `json:"unit"`
	Disabled bool   `json:"disabled"`
	Revision int64  `json:"revision"`
}
type ServiceAccounts struct {
	Items []ServiceAccount `json:"items"`
}
type NewServiceAccount struct {
	Name string `json:"name"`
	Role string `json:"role"`
	Unit string `json:"unit,omitempty"`
}
type CredentialScope struct {
	Name    string `json:"name"`
	Method  string `json:"method"`
	Path    string `json:"path"`
	Summary string `json:"summary"`
}
type CredentialScopes struct {
	Items []CredentialScope `json:"items"`
}
type CredentialQuery struct {
	Page
	UserID string `json:"userId,omitempty" in:"query"`
}
type CredentialSubject struct {
	UserID string `json:"userId,omitempty" in:"query"`
}
type AccessCredential struct {
	CanRotate bool     `json:"canRotate"`
	ID        string   `json:"id"`
	UserID    string   `json:"userId"`
	UserName  string   `json:"userName"`
	Name      string   `json:"name"`
	Scopes    []string `json:"scopes"`
	AllowedIP string   `json:"allowedIp"`
	PerMinute int      `json:"perMinute"`
	PerDay    int      `json:"perDay"`
	Today     int      `json:"today"`
	Calls     int64    `json:"calls"`
	LastUsed  int64    `json:"lastUsed"`
	CreatedAt int64    `json:"createdAt"`
	ExpiresAt int64    `json:"expiresAt"`
	Revoked   bool     `json:"revoked"`
	Revision  int64    `json:"revision"`
}
type AccessCredentials struct {
	Items []AccessCredential `json:"items"`
	Total int                `json:"total"`
}
type NewCredential struct {
	UserID    string   `json:"userId,omitempty"`
	Name      string   `json:"name"`
	Scopes    []string `json:"scopes"`
	AllowedIP string   `json:"allowedIp,omitempty"`
	PerMinute int      `json:"perMinute"`
	PerDay    int      `json:"perDay"`
	ExpiresAt int64    `json:"expiresAt"`
}
type CredentialSecret struct {
	Credential AccessCredential `json:"credential"`
	Secret     string           `json:"secret"`
}
type RotateCredential struct {
	Revision  int64 `json:"revision"`
	ExpiresAt int64 `json:"expiresAt"`
}
