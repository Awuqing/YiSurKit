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
