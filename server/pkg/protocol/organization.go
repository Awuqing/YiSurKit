package protocol

type OrgTeam struct {
	Key      string   `json:"key"`
	Kind     string   `json:"kind"`
	Name     string   `json:"name"`
	Unit     string   `json:"unit"`
	Leader   string   `json:"leader"`
	Members  []string `json:"members"`
	Enabled  bool     `json:"enabled"`
	Position int      `json:"position"`
	Revision int64    `json:"revision"`
}
type OrgTeams struct {
	Items []OrgTeam `json:"items"`
}
type RoleGrant struct {
	ID        string   `json:"id"`
	Subject   string   `json:"subject"`
	SubjectID string   `json:"subjectId"`
	Role      string   `json:"role"`
	Starts    int64    `json:"starts"`
	Ends      int64    `json:"ends"`
	Units     []string `json:"units"`
	Reason    string   `json:"reason"`
}
type RoleGrants struct {
	Items []RoleGrant `json:"items"`
	Total int         `json:"total"`
}
type AccessPreview struct {
	User    User          `json:"user"`
	Role    Role          `json:"role"`
	Grants  []RoleGrant   `json:"grants"`
	Actions []ActionScope `json:"actions"`
	Fields  []FieldRule   `json:"fields"`
}
type ActionScope struct {
	Action string   `json:"action"`
	Scope  string   `json:"scope"`
	Units  []string `json:"units"`
}
type FieldRule struct {
	Role     string `json:"role"`
	Field    string `json:"field"`
	Mode     string `json:"mode"`
	Editable bool   `json:"editable"`
	Export   bool   `json:"export"`
}
type FieldRules struct {
	Items []FieldRule `json:"items"`
}
type CopyRole struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

type RoleImpact struct {
	Items []ImpactedAccount `json:"items"`
	Total int               `json:"total"`
}
type ImpactedAccount struct {
	UserID  string `json:"userId"`
	Name    string `json:"name"`
	Unit    string `json:"unit"`
	Primary bool   `json:"primary"`
}
type OrgChangeFilter struct {
	Page
	UserID string `json:"userId,omitempty" in:"query" v:"max-length:128"`
}
type OrgChange struct {
	ID     string `json:"id"`
	Member string `json:"member"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Before string `json:"before"`
	After  string `json:"after"`
	Editor string `json:"editor"`
	At     int64  `json:"at"`
}
type OrgChanges struct {
	Items []OrgChange `json:"items"`
	Total int         `json:"total"`
}
