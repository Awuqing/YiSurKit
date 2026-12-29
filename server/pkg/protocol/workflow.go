package protocol

// 条件分支不执行用户脚本，只允许对申请的金额或分类做固定比较。
type WorkflowStep struct {
	Key       string   `json:"key"`
	Name      string   `json:"name"`
	Mode      string   `json:"mode"`
	Assignee  string   `json:"assignee,omitempty"`
	Targets   []string `json:"targets,omitempty"`
	Next      string   `json:"next,omitempty"`
	Condition string   `json:"condition,omitempty"`
	Threshold int64    `json:"threshold,omitempty"`
	Category  string   `json:"category,omitempty"`
	Match     string   `json:"match,omitempty"`
}
type WorkflowDesign struct {
	Key          string         `json:"key"`
	Name         string         `json:"name"`
	Version      int            `json:"version"`
	Revision     int64          `json:"revision"`
	Published    bool           `json:"published"`
	Enabled      bool           `json:"enabled"`
	StarterRoles []string       `json:"starterRoles,omitempty"`
	Steps        []WorkflowStep `json:"steps"`
	JobMethod    string         `json:"jobMethod,omitempty"`
	JobArguments string         `json:"jobArguments,omitempty"`
	CreatedAt    int64          `json:"createdAt,omitempty"`
}
type WorkflowDesignQuery struct {
	Page
	History bool   `json:"history,omitempty" in:"query"`
	Key     string `json:"key,omitempty" in:"query" v:"max-length:64"`
}
type WorkflowDesigns struct {
	Items []WorkflowDesign `json:"items"`
	Total int              `json:"total"`
}
type WorkflowStart struct {
	EventID  string   `json:"eventId"`
	Key      string   `json:"key"`
	Version  int      `json:"version"`
	Title    string   `json:"title"`
	Category string   `json:"category"`
	Amount   int64    `json:"amount"`
	Notes    string   `json:"notes,omitempty"`
	Copies   []string `json:"copies,omitempty"`
}
type WorkflowAction struct {
	Revision int64  `json:"revision"`
	Action   string `json:"action"`
	Comment  string `json:"comment,omitempty"`
	UserID   string `json:"userId,omitempty"`
}
type WorkflowInboxQuery struct {
	Page
	Box   string `json:"box,omitempty" in:"query" v:"max-length:16"`
	State string `json:"state,omitempty" in:"query" v:"max-length:32"`
	Word  string `json:"word,omitempty" in:"query" v:"max-length:128"`
}
type WorkflowCase struct {
	ID          string `json:"id"`
	Key         string `json:"key"`
	Name        string `json:"name"`
	Version     int    `json:"version"`
	ApplicantID string `json:"applicantId"`
	Applicant   string `json:"applicant"`
	Title       string `json:"title"`
	Category    string `json:"category"`
	Amount      int64  `json:"amount"`
	Notes       string `json:"notes,omitempty"`
	Step        string `json:"step"`
	StepName    string `json:"stepName"`
	State       string `json:"state"`
	JobID       string `json:"jobId,omitempty"`
	Revision    int64  `json:"revision"`
	CreatedAt   int64  `json:"createdAt"`
	UpdatedAt   int64  `json:"updatedAt"`
}
type WorkflowCases struct {
	Items []WorkflowCase `json:"items"`
	Total int            `json:"total"`
}
type WorkflowPerson struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	State string `json:"state"`
	Step  string `json:"step"`
}
type WorkflowEvent struct {
	Actor     string `json:"actor"`
	Name      string `json:"name"`
	Action    string `json:"action"`
	Step      string `json:"step"`
	Recipient string `json:"recipient,omitempty"`
	Comment   string `json:"comment,omitempty"`
	CreatedAt int64  `json:"createdAt"`
}
type WorkflowDetail struct {
	Case         WorkflowCase     `json:"case"`
	Steps        []WorkflowStep   `json:"steps"`
	Participants []WorkflowPerson `json:"participants"`
	History      []WorkflowEvent  `json:"history"`
	Actions      []string         `json:"actions"`
}
