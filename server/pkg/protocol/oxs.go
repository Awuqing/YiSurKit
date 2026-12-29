package protocol

// 节点只保留服务端连接别名，端点和密钥均不进入 API。
type OxsNode struct {
	Alias      string `json:"alias"`
	Driver     string `json:"driver"`
	Connection string `json:"connection,omitempty"`
	Bucket     string `json:"bucket,omitempty"`
	Region     string `json:"region,omitempty"`
	Capacity   int64  `json:"capacity,omitempty"`
}
type OxsRule struct {
	Node     string `json:"node"`
	Tenant   string `json:"tenant,omitempty"`
	Module   string `json:"module,omitempty"`
	Media    string `json:"media,omitempty"`
	MinBytes int64  `json:"minBytes,omitempty"`
	MaxBytes int64  `json:"maxBytes,omitempty"`
}
type OxsQuota struct {
	Kind      string `json:"kind"`
	Subject   string `json:"subject"`
	Capacity  int64  `json:"capacity"`
	MaxUpload int64  `json:"maxUpload,omitempty"`
}
type OxsPolicy struct {
	Revision      int64      `json:"revision"`
	Default       string     `json:"default"`
	Nodes         []OxsNode  `json:"nodes"`
	Rules         []OxsRule  `json:"rules"`
	Quotas        []OxsQuota `json:"quotas"`
	TrashDays     int        `json:"trashDays,omitempty"`
	TemporaryDays int        `json:"temporaryDays,omitempty"`
}
type OxsSpace struct {
	Node     string `json:"node"`
	Files    int64  `json:"files"`
	Bytes    int64  `json:"bytes"`
	Physical int64  `json:"physical"`
	Capacity int64  `json:"capacity,omitempty"`
	FreeDisk int64  `json:"freeDisk,omitempty"`
}
type OxsTraffic struct {
	Day      string `json:"day"`
	Node     string `json:"node"`
	Reads    int64  `json:"reads"`
	Incoming int64  `json:"incoming"`
	Outgoing int64  `json:"outgoing"`
}
type OxsStatus struct {
	Through string       `json:"through"`
	Scanner bool         `json:"scanner"`
	Policy  OxsPolicy    `json:"policy"`
	Driver  string       `json:"driver"`
	Tenant  string       `json:"tenant,omitempty"`
	Space   []OxsSpace   `json:"space"`
	Traffic []OxsTraffic `json:"traffic"`
}
type OxsProbe struct {
	Node    string `json:"node"`
	Stage   string `json:"stage"`
	Elapsed int64  `json:"elapsed"`
}
type OxsMove struct {
	Source   string `json:"source"`
	Target   string `json:"target"`
	Revision int64  `json:"revision"`
}
type OxsMoved struct {
	Migrated  string `json:"migrated,omitempty"`
	Remaining int64  `json:"remaining"`
}
type OxsSearch struct {
	Page
	Name      string `json:"name,omitempty" in:"query" v:"max-length:128"`
	Folder    string `json:"folder,omitempty" in:"query" v:"max-length:256"`
	Category  string `json:"category,omitempty" in:"query" v:"max-length:48"`
	Reference string `json:"reference,omitempty" in:"query" v:"max-length:128"`
	View      string `json:"view,omitempty" in:"query" v:"max-length:16"`
	Parent    string `json:"parent,omitempty" in:"query" v:"max-length:64"`
}
type OxsAsset struct {
	File      File   `json:"file"`
	Folder    string `json:"folder,omitempty"`
	Category  string `json:"category,omitempty"`
	Module    string `json:"module,omitempty"`
	Media     string `json:"media,omitempty"`
	Access    string `json:"access"`
	Subject   string `json:"subject,omitempty"`
	Reference string `json:"reference,omitempty"`
	TrashedAt int64  `json:"trashedAt,omitempty"`
	ExpiresAt int64  `json:"expiresAt,omitempty"`
	Revision  int64  `json:"revision"`
	Parent    string `json:"parent,omitempty"`
}
type OxsAssets struct {
	Items []OxsAsset `json:"items"`
	Total int        `json:"total"`
}
type OxsEdit struct {
	ID       string `json:"id"`
	Revision int64  `json:"revision"`
}
type OxsChange struct {
	ParentRevision int64     `json:"parentRevision,omitempty"`
	Items          []OxsEdit `json:"items"`
	Action         string    `json:"action"`
	Name           string    `json:"name,omitempty"`
	Folder         string    `json:"folder,omitempty"`
	Category       string    `json:"category,omitempty"`
	Access         string    `json:"access,omitempty"`
	Subject        string    `json:"subject,omitempty"`
	Reference      string    `json:"reference,omitempty"`
	ExpiresAt      int64     `json:"expiresAt,omitempty"`
}
type OxsBegin struct {
	Ticket   string `json:"ticket,omitempty"`
	Sample   []byte `json:"sample"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Digest   string `json:"digest"`
	Module   string `json:"module,omitempty"`
	Folder   string `json:"folder,omitempty"`
	Category string `json:"category,omitempty"`
	Replace  string `json:"replace,omitempty"`
	Revision int64  `json:"revision,omitempty"`
}
type OxsUpload struct {
	ID        string `json:"id"`
	PartSize  int    `json:"partSize"`
	Parts     []int  `json:"parts"`
	ExpiresAt int64  `json:"expiresAt"`
	Reused    bool   `json:"reused"`
}
type OxsPart struct {
	Index int    `json:"index"`
	Data  []byte `json:"data"`
}
type OxsRead struct {
	Index   int    `json:"index,omitempty" in:"query" v:"min:0"`
	Digest  string `json:"digest,omitempty" in:"query" v:"max-length:64"`
	Purpose string `json:"purpose,omitempty" in:"query" v:"max-length:16"`
}

type OxsShareOptions struct {
	Public      bool  `json:"public,omitempty"`
	Revision    int64 `json:"revision"`
	ExpiresIn   int64 `json:"expiresIn,omitempty"`
	Uses        int   `json:"uses,omitempty"`
	PreviewOnly bool  `json:"previewOnly,omitempty"`
	Revoke      bool  `json:"revoke,omitempty"`
}
type OxsLink struct {
	Path      string `json:"path,omitempty"`
	ExpiresAt int64  `json:"expiresAt,omitempty"`
}
type OxsReference struct {
	Kind string `json:"kind"`
	Key  string `json:"key,omitempty"`
}
type OxsReferences struct {
	Items      []OxsReference `json:"items"`
	More       bool           `json:"more"`
	Incomplete bool           `json:"incomplete"`
	Published  bool           `json:"published"`
	CanPublish bool           `json:"canPublish"`
}
type OxsTicketRequest struct {
	Ticket    string `json:"ticket,omitempty"`
	Folder    string `json:"folder,omitempty"`
	Reference string `json:"reference,omitempty"`
	ExpiresIn int64  `json:"expiresIn,omitempty"`
}
type OxsTicketInfo struct {
	Path      string `json:"path,omitempty"`
	Folder    string `json:"folder,omitempty"`
	Reference string `json:"reference,omitempty"`
	ExpiresAt int64  `json:"expiresAt"`
}
type OxsFolder struct {
	Path     string `json:"path"`
	Access   string `json:"access"`
	Subject  string `json:"subject,omitempty"`
	Revision int64  `json:"revision"`
}
type OxsFolders struct {
	Items []OxsFolder `json:"items"`
}
type OxsFolderItem struct {
	Path     string `json:"path"`
	Revision int64  `json:"revision"`
}
type OxsFolderChange struct {
	Items    []OxsFolderItem `json:"items,omitempty"`
	Action   string          `json:"action"`
	Path     string          `json:"path"`
	Target   string          `json:"target,omitempty"`
	Access   string          `json:"access,omitempty"`
	Subject  string          `json:"subject,omitempty"`
	Revision int64           `json:"revision"`
}
