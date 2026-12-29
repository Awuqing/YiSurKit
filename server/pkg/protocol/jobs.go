package protocol

// JobSpec 的 Arguments 是按注册方法校验的 JSON 对象字符串。
// 调度、队列和执行记录使用 Unix 秒，DurationMs 为毫秒，SuccessRate 为万分比。
type JobParameter struct {
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Required    bool   `json:"required"`
	Description string `json:"description"`
}

type JobMethod struct {
	Key         string         `json:"key"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  []JobParameter `json:"parameters"`
}

type JobSpec struct {
	WaitPolicy       string `json:"waitPolicy,omitempty"`
	TimeoutPolicy    string `json:"timeoutPolicy,omitempty"`
	Node             string `json:"node"`
	Method           string `json:"method"`
	Arguments        string `json:"arguments"`
	Queue            string `json:"queue"`
	Priority         int    `json:"priority"`
	TimeoutSeconds   int64  `json:"timeoutSeconds"`
	WaitSeconds      int64  `json:"waitSeconds"`
	Retries          int    `json:"retries"`
	RetrySeconds     int64  `json:"retrySeconds"`
	Backoff          string `json:"backoff"`
	RetentionSeconds int64  `json:"retentionSeconds"`
}

type JobRule struct {
	Kind            string `json:"kind"`
	Timezone        string `json:"timezone"`
	Expression      string `json:"expression"`
	IntervalSeconds int64  `json:"intervalSeconds"`
	At              int64  `json:"at"`
}
type JobTimes struct {
	Times []int64 `json:"times"`
}
type JobRouting struct {
	Queue    string `json:"queue"`
	Priority int    `json:"priority"`
	Node     string `json:"node"`
	Position string `json:"position"`
	Revision int64  `json:"revision"`
}

type JobSchedule struct {
	Key             string  `json:"key"`
	Name            string  `json:"name"`
	Spec            JobSpec `json:"spec"`
	Kind            string  `json:"kind"`
	Expression      string  `json:"expression"`
	Timezone        string  `json:"timezone"`
	IntervalSeconds int64   `json:"intervalSeconds"`
	At              int64   `json:"at"`
	Overlap         string  `json:"overlap"`
	Parallelism     int     `json:"parallelism"`
	Missed          string  `json:"missed"`
	Enabled         bool    `json:"enabled"`
	NextAt          int64   `json:"nextAt"`
	LastAt          int64   `json:"lastAt"`
	Skipped         int64   `json:"skipped"`
	Revision        int64   `json:"revision"`
}

type JobSchedules struct {
	Items []JobSchedule `json:"items"`
	Total int           `json:"total"`
}

type JobSubmit struct {
	Spec           JobSpec `json:"spec"`
	IdempotencyKey string  `json:"idempotencyKey"`
}

type JobTrigger struct {
	IdempotencyKey string `json:"idempotencyKey"`
	Revision       int64  `json:"revision"`
}

type JobTarget struct {
	ID       string `json:"id"`
	Revision int64  `json:"revision"`
}

type JobControl struct {
	Action  string      `json:"action"`
	Targets []JobTarget `json:"targets"`
}

type JobConcurrency struct {
	Limit    int   `json:"limit"`
	Revision int64 `json:"revision"`
}

type JobItem struct {
	WaitTimeouts    int     `json:"waitTimeouts,omitempty"`
	LastWaitTimeout int64   `json:"lastWaitTimeout,omitempty"`
	EventResource   string  `json:"eventResource,omitempty"`
	EventVersion    int     `json:"eventVersion,omitempty"`
	EventID         string  `json:"eventId,omitempty"`
	TraceID         string  `json:"traceId,omitempty"`
	ScheduleAt      int64   `json:"scheduleAt,omitempty"`
	ID              string  `json:"id"`
	Method          string  `json:"method"`
	Spec            JobSpec `json:"spec"`
	Source          string  `json:"source"`
	Schedule        string  `json:"schedule"`
	Event           string  `json:"event"`
	State           string  `json:"state"`
	Node            string  `json:"node"`
	Actor           string  `json:"actor"`
	Attempt         int     `json:"attempt"`
	Processed       int64   `json:"processed"`
	Total           int64   `json:"total"`
	CreatedAt       int64   `json:"createdAt"`
	ReadyAt         int64   `json:"readyAt"`
	StartedAt       int64   `json:"startedAt"`
	EndedAt         int64   `json:"endedAt"`
	Result          string  `json:"result"`
	FileID          string  `json:"fileId"`
	ExpiresAt       int64   `json:"expiresAt"`
	ErrorCode       string  `json:"errorCode"`
	Detail          string  `json:"detail"`
	Revision        int64   `json:"revision"`
}

type JobItems struct {
	Items []JobItem `json:"items"`
	Total int       `json:"total"`
}

type JobAttempt struct {
	Number     int    `json:"number"`
	Node       string `json:"node"`
	StartedAt  int64  `json:"startedAt"`
	EndedAt    int64  `json:"endedAt"`
	DurationMs int64  `json:"durationMs"`
	State      string `json:"state"`
	Processed  int64  `json:"processed"`
	Total      int64  `json:"total"`
	ErrorCode  string `json:"errorCode"`
	Detail     string `json:"detail"`
}

type JobDetail struct {
	WaitUntil  int64        `json:"waitUntil"`
	DurationMs int64        `json:"durationMs"`
	Expired    bool         `json:"expired"`
	Job        JobItem      `json:"job"`
	Attempts   []JobAttempt `json:"attempts"`
}

type JobNode struct {
	ID       string `json:"id"`
	LastSeen int64  `json:"lastSeen"`
	Running  int    `json:"running"`
}

type JobOverview struct {
	Methods     []JobMethod    `json:"methods"`
	Nodes       []JobNode      `json:"nodes"`
	Concurrency JobConcurrency `json:"concurrency"`
	Maximum     int            `json:"maximum"`
	Waiting     int            `json:"waiting"`
	Running     int            `json:"running"`
	Paused      int            `json:"paused"`
	Succeeded   int            `json:"succeeded"`
	Failed      int            `json:"failed"`
	TimedOut    int            `json:"timedOut"`
	AverageMs   int64          `json:"averageMs"`
	SuccessRate int            `json:"successRate"`
	OldestAt    int64          `json:"oldestAt"`
	Change      int64          `json:"change"`
}

type JobQuery struct {
	Source   string `json:"source,omitempty" in:"query" v:"in:business,event,manual,schedule"`
	Offset   int    `json:"offset,omitempty" in:"query" v:"min:0"`
	Limit    int    `json:"limit,omitempty" in:"query" d:"20" v:"between:1,200"`
	State    string `json:"state,omitempty" in:"query" v:"max-length:32"`
	Queue    string `json:"queue,omitempty" in:"query" v:"max-length:64"`
	Method   string `json:"method,omitempty" in:"query" v:"max-length:64"`
	Schedule string `json:"schedule,omitempty" in:"query" v:"max-length:64"`
}
