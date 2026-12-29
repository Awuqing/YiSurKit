package protocol

// ModuleInfo 描述当前实例内编译的可选功能。未授权的模块也可从配置清单识别。
type ModuleInfo struct {
	Key          string   `json:"key"`
	Name         string   `json:"name"`
	Version      string   `json:"version"`
	Description  string   `json:"description,omitempty"`
	Plugin       bool     `json:"plugin,omitempty"`
	Restricted   bool     `json:"restricted,omitempty"`
	RoleGate     string   `json:"roleGate,omitempty"`
	Dependencies []string `json:"dependencies"`
	Enabled      bool     `json:"enabled"`
	Routes       int      `json:"routes"`
}
type ModuleOffer struct {
	Product string `json:"product"`
	Edition string `json:"edition"`
	Plan    string `json:"plan"`
}
type ModuleHistoryQuery struct {
	Page
	Module string `json:"module,omitempty" in:"query" v:"max-length:63"`
}
type ModuleChange struct {
	ID       string `json:"id"`
	Key      string `json:"key"`
	Name     string `json:"name"`
	Action   string `json:"action"`
	Previous string `json:"previous,omitempty"`
	Version  string `json:"version"`
	At       int64  `json:"at"`
}
type ModuleChanges struct {
	Items []ModuleChange `json:"items"`
	Total int            `json:"total"`
}
type ScaffoldRequest struct {
	Key     string `json:"key" v:"max-length:40"`
	Title   string `json:"title" v:"max-length:32"`
	Preview bool   `json:"preview"`
}
type ScaffoldFiles struct {
	Files       []string `json:"files"`
	Route       string   `json:"route"`
	Permissions []string `json:"permissions"`
}
