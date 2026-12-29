package protocol

import "encoding/json"

type Brand struct {
	Favicon   string `json:"favicon,omitempty"`
	Name      string `json:"name"`
	Logo      string `json:"logo"`
	Greeting  string `json:"greeting"`
	Copyright string `json:"copyright"`
	Primary   string `json:"primary"`
	Language  string `json:"language"`
}
type Translation struct {
	Key     string `json:"key"`
	Chinese string `json:"chinese"`
	English string `json:"english"`
}
type NavigationRule struct {
	Key      string `json:"key"`
	Hidden   bool   `json:"hidden"`
	Retain   bool   `json:"retain"`
	External string `json:"external"`
	Params   string `json:"params"`
}
type Downtime struct {
	Enabled bool     `json:"enabled"`
	Message string   `json:"message"`
	Start   int64    `json:"start"`
	End     int64    `json:"end"`
	Users   []string `json:"users"`
}
type Rollout struct {
	Key       string   `json:"key"`
	Enabled   bool     `json:"enabled"`
	Percent   int      `json:"percent"`
	Operation string   `json:"operation"`
	Users     []string `json:"users"`
	Roles     []string `json:"roles"`
}
type SiteControls struct {
	Revision    int64            `json:"revision"`
	Brand       Brand            `json:"brand"`
	Maintenance Downtime         `json:"maintenance"`
	Words       []Translation    `json:"words"`
	Rules       []NavigationRule `json:"rules"`
	Flags       []Rollout        `json:"flags"`
}
type PublicSite struct {
	Revision    int64  `json:"revision"`
	Brand       Brand  `json:"brand"`
	Maintenance string `json:"maintenance"`
}
type Preferences struct {
	Homepage      string   `json:"homepage,omitempty"`
	NumberFormat  string   `json:"numberFormat,omitempty"`
	Layout        string   `json:"layout,omitempty"`
	Tabs          bool     `json:"tabs,omitempty"`
	HiddenColumns []string `json:"hiddenColumns,omitempty"`
	Language      string   `json:"language"`
	Mode          string   `json:"mode"`
	Timezone      string   `json:"timezone"`
	Currency      string   `json:"currency"`
	DateFormat    string   `json:"dateFormat"`
	Dense         bool     `json:"dense"`
	Collapsed     bool     `json:"collapsed"`
	PageSize      int      `json:"pageSize"`
	Revision      int64    `json:"revision"`
}
type SiteFeatures struct {
	Enabled     []string         `json:"enabled"`
	Words       []Translation    `json:"words"`
	Rules       []NavigationRule `json:"rules"`
	Preferences Preferences      `json:"preferences"`
}
type ConfigNode struct {
	ID         string `json:"id"`
	Revision   int64  `json:"revision"`
	ObservedAt int64  `json:"observedAt"`
	Online     bool   `json:"online"`
	Current    bool   `json:"current"`
}
type ConfigStatus struct {
	Environment string       `json:"environment"`
	Revision    int64        `json:"revision"`
	Nodes       []ConfigNode `json:"nodes"`
}

type ConfigFilter struct {
	Page
	Kind string `json:"kind,omitempty" in:"query" v:"in:dictionary,parameter,setting,site"`
	Key  string `json:"key,omitempty" in:"query" v:"max-length:63"`
}
type ConfigRecord struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Key      string `json:"key"`
	Action   string `json:"action"`
	Revision int64  `json:"revision"`
	Editor   string `json:"editor"`
	Time     int64  `json:"time"`
}
type ConfigHistory struct {
	Items []ConfigRecord `json:"items"`
	Total int            `json:"total"`
}
type ConfigDiff struct {
	Record  ConfigRecord    `json:"record"`
	Current int64           `json:"current"`
	Before  json.RawMessage `json:"before"`
	After   json.RawMessage `json:"after"`
}
type ConfigRestore struct {
	Revision int64  `json:"revision"`
	Side     string `json:"side"`
}
type DictNode struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Parent   string `json:"parent"`
	Position int    `json:"position"`
	Enabled  bool   `json:"enabled"`
}
type DictionaryTree struct {
	Nodes    []DictNode `json:"nodes"`
	Revision int64      `json:"revision"`
}
