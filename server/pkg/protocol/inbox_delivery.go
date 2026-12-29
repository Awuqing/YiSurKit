package protocol

type NoticeRule struct {
	Kind     string   `json:"kind"`
	Channels []string `json:"channels"`
}
type NoticeSettings struct {
	Language   string       `json:"language"`
	Timezone   string       `json:"timezone"`
	QuietStart string       `json:"quietStart,omitempty"`
	QuietEnd   string       `json:"quietEnd,omitempty"`
	Rules      []NoticeRule `json:"rules"`
	Phone      string       `json:"phone,omitempty"`
	PushToken  string       `json:"pushToken,omitempty"`
	ClearPhone bool         `json:"clearPhone,omitempty"`
	ClearPush  bool         `json:"clearPush,omitempty"`
	Revision   int64        `json:"revision"`
}
type NoticePreferences struct {
	Devices        []PushDevice   `json:"devices"`
	Settings       NoticeSettings `json:"settings"`
	Available      []string       `json:"available"`
	ReportChannels []string       `json:"reportChannels,omitempty"`
	PhoneReady     bool           `json:"phoneReady"`
	MailReady      bool           `json:"mailReady"`
	PushReady      bool           `json:"pushReady"`
}
type PushDevice struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Platform  string `json:"platform"`
	UpdatedAt int64  `json:"updatedAt"`
	Revision  int64  `json:"revision"`
}
type PushRegistration struct {
	ID       string `json:"id,omitempty"`
	Name     string `json:"name"`
	Platform string `json:"platform"`
	Token    string `json:"token"`
	Revision int64  `json:"revision,omitempty"`
}

func (PushRegistration) String() string     { return "PushRegistration{redacted}" }
func (v PushRegistration) GoString() string { return v.String() }

type NoticeValue struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}
type NoticeVariant struct {
	Language string `json:"language,omitempty"`
	Channel  string `json:"channel,omitempty"`
	Subject  string `json:"subject"`
	Body     string `json:"body"`
}
type NoticeTemplate struct {
	HeadVersion int             `json:"headVersion,omitempty"`
	Key         string          `json:"key"`
	Version     int             `json:"version"`
	Kind        string          `json:"kind"`
	Subject     string          `json:"subject"`
	Body        string          `json:"body"`
	Variables   []string        `json:"variables,omitempty"`
	Variants    []NoticeVariant `json:"variants,omitempty"`
	Published   bool            `json:"published"`
	CreatedAt   int64           `json:"createdAt,omitempty"`
}
type NoticeTemplates struct {
	Items []NoticeTemplate `json:"items"`
	Total int              `json:"total"`
}
type NoticePreview struct {
	Template NoticeTemplate `json:"template"`
	Values   []NoticeValue  `json:"values,omitempty"`
	Channel  string         `json:"channel,omitempty"`
	Language string         `json:"language,omitempty"`
}
type NoticeTest struct {
	NoticePreview
	EventID string `json:"eventId"`
}
type AnnouncementInput struct {
	DelaySeconds    int           `json:"delaySeconds,omitempty"`
	PreferBackup    []string      `json:"preferBackup,omitempty"`
	EventID         string        `json:"eventId"`
	Audience        string        `json:"audience"`
	Recipients      []string      `json:"recipients,omitempty"`
	Channels        []string      `json:"channels"`
	Kind            string        `json:"kind"`
	Subject         string        `json:"subject,omitempty"`
	Body            string        `json:"body,omitempty"`
	Template        string        `json:"template,omitempty"`
	Version         int           `json:"version,omitempty"`
	Values          []NoticeValue `json:"values,omitempty"`
	Target          string        `json:"target,omitempty"`
	Priority        int           `json:"priority,omitempty"`
	Pinned          bool          `json:"pinned,omitempty"`
	Confirm         bool          `json:"confirm,omitempty"`
	SendAt          int64         `json:"sendAt,omitempty"`
	ExpiresAt       int64         `json:"expiresAt,omitempty"`
	Interval        int           `json:"interval,omitempty"`
	Repeat          int           `json:"repeat,omitempty"`
	HTML            bool          `json:"html,omitempty"`
	Attachment      string        `json:"attachment,omitempty"`
	AlertKey        string        `json:"alertKey,omitempty"`
	SuppressSeconds int           `json:"suppressSeconds,omitempty"`
	Recovered       bool          `json:"recovered,omitempty"`
}
type Announcement struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"`
	Subject     string   `json:"subject"`
	Audience    string   `json:"audience"`
	Channels    []string `json:"channels"`
	State       string   `json:"state"`
	NextAt      int64    `json:"nextAt"`
	CreatedAt   int64    `json:"createdAt"`
	Merged      int      `json:"merged"`
	Sent        int      `json:"sent"`
	Read        int      `json:"read"`
	Confirmed   int      `json:"confirmed"`
	Unconfirmed int      `json:"unconfirmed"`
}
type Announcements struct {
	Items []Announcement `json:"items"`
	Total int            `json:"total"`
}
type DeliveryQuery struct {
	Page
	NoticeID    string `json:"noticeId,omitempty" in:"query" v:"max-length:64"`
	Channel     string `json:"channel,omitempty" in:"query" v:"max-length:32"`
	State       string `json:"state,omitempty" in:"query" v:"max-length:32"`
	Unconfirmed bool   `json:"unconfirmed,omitempty" in:"query"`
}
type NoticeDelivery struct {
	DeviceID    string `json:"deviceId,omitempty"`
	ID          string `json:"id"`
	NoticeID    string `json:"noticeId"`
	UserID      string `json:"userId"`
	Name        string `json:"name"`
	Subject     string `json:"subject"`
	Body        string `json:"body"`
	Channel     string `json:"channel"`
	Route       string `json:"route"`
	State       string `json:"state"`
	Reason      string `json:"reason"`
	Attempts    int    `json:"attempts"`
	DueAt       int64  `json:"dueAt"`
	SentAt      int64  `json:"sentAt"`
	ReceiptAt   int64  `json:"receiptAt,omitempty"`
	ReadAt      int64  `json:"readAt"`
	ConfirmedAt int64  `json:"confirmedAt"`
	DurationMS  int64  `json:"durationMs"`
	CostMicros  int64  `json:"costMicros"`
}
type DeliveryTotal struct {
	Channel        string `json:"channel"`
	State          string `json:"state"`
	Count          int    `json:"count"`
	Attempts       int    `json:"attempts"`
	Receipts       int    `json:"receipts"`
	ReceiptSeconds int64  `json:"receiptSeconds"`
	DurationMS     int64  `json:"durationMs"`
	CostMicros     int64  `json:"costMicros"`
}
type NoticeDeliveries struct {
	Items []NoticeDelivery `json:"items"`
	Total int              `json:"total"`
	Stats []DeliveryTotal  `json:"stats"`
}
type DeliveryAction struct {
	Action     string `json:"action"`
	CostMicros int64  `json:"costMicros,omitempty"`
}

type DeliveryReceipt struct {
	ID         string `json:"id"`
	Route      string `json:"route"`
	Attempt    int    `json:"attempt"`
	State      string `json:"state"`
	CostMicros int64  `json:"costMicros"`
	Timestamp  int64  `json:"timestamp"`
	Signature  string `json:"signature"`
}

func (DeliveryReceipt) String() string     { return "DeliveryReceipt{redacted}" }
func (v DeliveryReceipt) GoString() string { return v.String() }
