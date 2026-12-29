package protocol

type ResourceKind struct {
	Key     string           `json:"key"`
	Name    string           `json:"name"`
	Actions []ResourceAction `json:"actions"`
}
type ResourceAction struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}
type ResourceGrantInput struct {
	Kind       string `json:"kind"`
	ResourceID string `json:"resourceId"`
	Action     string `json:"action"`
	Subject    string `json:"subject"`
	SubjectID  string `json:"subjectId"`
	Starts     int64  `json:"starts"`
	Ends       int64  `json:"ends"`
	Reason     string `json:"reason"`
}
type ResourceGrant struct {
	ResourceGrantInput
	ID        string `json:"id"`
	Name      string `json:"name"`
	Recipient string `json:"recipient"`
}
type ResourceGrantQuery struct {
	Page
	Kind       string `json:"kind,omitempty" in:"query" v:"max-length:63"`
	ResourceID string `json:"resourceId,omitempty" in:"query" v:"max-length:128"`
	SubjectID  string `json:"subjectId,omitempty" in:"query" v:"max-length:128"`
}
type ResourceGrants struct {
	Kinds []ResourceKind  `json:"kinds"`
	Items []ResourceGrant `json:"items"`
	Total int             `json:"total"`
}
