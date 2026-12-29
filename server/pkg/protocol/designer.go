package protocol

type DesignerOption struct {
	Numeric bool   `json:"numeric,omitempty"`
	Value   string `json:"value"`
	Label   string `json:"label"`
	Parent  string `json:"parent,omitempty"`
}
type DesignerField struct {
	Key          string           `json:"key"`
	Label        string           `json:"label"`
	Kind         string           `json:"kind"`
	Hint         string           `json:"hint,omitempty"`
	Width        int              `json:"width,omitempty"`
	Required     bool             `json:"required,omitempty"`
	Limit        int              `json:"limit,omitempty"`
	Min          string           `json:"min,omitempty"`
	Max          string           `json:"max,omitempty"`
	Pattern      string           `json:"pattern,omitempty"`
	Format       string           `json:"format,omitempty"`
	Initial      string           `json:"initial,omitempty"`
	Source       string           `json:"source,omitempty"`
	LabelKey     string           `json:"labelKey,omitempty"`
	ParentKey    string           `json:"parentKey,omitempty"`
	Options      []DesignerOption `json:"options,omitempty"`
	Parent       string           `json:"parent,omitempty"`
	ShowIf       string           `json:"showIf,omitempty"`
	ShowValue    string           `json:"showValue,omitempty"`
	RequireIf    string           `json:"requireIf,omitempty"`
	RequireValue string           `json:"requireValue,omitempty"`
	Left         string           `json:"left,omitempty"`
	Right        string           `json:"right,omitempty"`
	Operator     string           `json:"operator,omitempty"`
	Readers      []string         `json:"readers,omitempty"`
	Writers      []string         `json:"writers,omitempty"`
	ReadOnly     bool             `json:"readOnly,omitempty"`
}
type DesignerChart struct {
	Body      string `json:"body,omitempty"`
	Compare   string `json:"compare,omitempty"`
	Second    string `json:"second,omitempty"`
	Key       string `json:"key"`
	Title     string `json:"title"`
	Kind      string `json:"kind"`
	Source    string `json:"source"`
	Group     string `json:"group,omitempty"`
	Field     string `json:"field,omitempty"`
	Aggregate string `json:"aggregate"`
	Filter    string `json:"filter,omitempty"`
	Equals    string `json:"equals,omitempty"`
	Width     int    `json:"width,omitempty"`
	Height    int    `json:"height,omitempty"`
}
type DesignerDocument struct {
	Key         string          `json:"key"`
	Title       string          `json:"title"`
	Kind        string          `json:"kind"`
	Description string          `json:"description,omitempty"`
	Scope       string          `json:"scope,omitempty"`
	Fields      []DesignerField `json:"fields,omitempty"`
	Charts      []DesignerChart `json:"charts,omitempty"`
	Viewers     []string        `json:"viewers,omitempty"`
	Submitters  []string        `json:"submitters,omitempty"`
	Exporters   []string        `json:"exporters,omitempty"`
	Revision    int64           `json:"revision"`
	Version     int64           `json:"version"`
}
type DesignerItem struct {
	Key          string                `json:"key"`
	Title        string                `json:"title"`
	Kind         string                `json:"kind"`
	State        string                `json:"state"`
	Revision     int64                 `json:"revision"`
	Version      int64                 `json:"version"`
	Modified     int64                 `json:"modified"`
	CanEdit      bool                  `json:"canEdit"`
	CanSubmit    bool                  `json:"canSubmit"`
	CanExport    bool                  `json:"canExport"`
	CanSubscribe bool                  `json:"canSubscribe"`
	Minutes      int                   `json:"minutes,omitempty"`
	Subscription *DesignerSubscription `json:"subscription,omitempty"`
	NextAt       int64                 `json:"nextAt,omitempty"`
	Retrying     bool                  `json:"retrying,omitempty"`
}
type DesignerSource struct {
	Key   string `json:"key"`
	Title string `json:"title"`
}
type DesignerCatalog struct {
	Reminders []string         `json:"reminders,omitempty"`
	Timezone  string           `json:"timezone,omitempty"`
	Items     []DesignerItem   `json:"items"`
	Roles     []DesignerOption `json:"roles"`
	Sources   []DesignerSource `json:"sources"`
	Favorites []string         `json:"favorites"`
}
type DesignerSources struct {
	Source string `json:"source" in:"query" v:"max-length:96"`
}
type DesignerColumns struct {
	Items []DesignerOption `json:"items"`
}
type DesignerQuery struct {
	Draft   bool  `json:"draft,omitempty" in:"query"`
	Version int64 `json:"version,omitempty" in:"query" v:"min:0"`
}
type DesignerSave struct {
	Document DesignerDocument `json:"document"`
	Publish  bool             `json:"publish,omitempty"`
}
type DesignerChange struct {
	Revision int64  `json:"revision"`
	Action   string `json:"action"`
	Version  int64  `json:"version,omitempty"`
}
type DesignerVersion struct {
	Version   int64  `json:"version"`
	Title     string `json:"title"`
	CreatedAt int64  `json:"createdAt"`
}
type DesignerVersions struct {
	Items []DesignerVersion `json:"items"`
	Total int               `json:"total"`
}
type DesignerValue struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}
type DesignerInput struct {
	Version int64           `json:"version"`
	Values  []DesignerValue `json:"values"`
}
type DesignerEntry struct {
	ID        string          `json:"id"`
	Author    string          `json:"author"`
	CreatedAt int64           `json:"createdAt"`
	Version   int64           `json:"version"`
	Values    []DesignerValue `json:"values"`
}
type DesignerEntries struct {
	Items []DesignerEntry `json:"items"`
	Total int             `json:"total"`
}
type DesignerPoint struct {
	Group string  `json:"group"`
	Value float64 `json:"value"`
	Count int     `json:"count"`
}
type DesignerSeries struct {
	Key    string          `json:"key"`
	Total  int             `json:"total"`
	Points []DesignerPoint `json:"points"`
}
type DesignerReport struct {
	Version int64            `json:"version"`
	At      int64            `json:"at"`
	Charts  []DesignerSeries `json:"charts"`
}
type DesignerDownload struct {
	Data []byte `json:"data"`
	Rows int    `json:"rows"`
}
type DesignerSubscription struct {
	Minutes   int      `json:"minutes"`
	At        string   `json:"at,omitempty"`
	Timezone  string   `json:"timezone,omitempty"`
	Weekday   int      `json:"weekday,omitempty"`
	Reminders []string `json:"reminders,omitempty"`
}
type DesignerFavorites struct {
	Keys []string `json:"keys"`
}

type DesignerRendered struct {
	Document DesignerDocument `json:"document"`
	Report   DesignerReport   `json:"report"`
}

type DesignerHomeQuery struct {
	Role string `json:"role,omitempty" in:"query" v:"max-length:64"`
}
type DesignerWidget struct {
	Kind  string `json:"kind"`
	Key   string `json:"key,omitempty"`
	Chart string `json:"chart,omitempty"`
	Note  string `json:"note,omitempty"`
	Width int    `json:"width"`
}
type DesignerHomeChange struct {
	Role     string           `json:"role,omitempty"`
	Revision int64            `json:"revision"`
	Reset    bool             `json:"reset,omitempty"`
	Widgets  []DesignerWidget `json:"widgets"`
}
type DesignerHomeChoice struct {
	Kind  string `json:"kind"`
	Key   string `json:"key"`
	Chart string `json:"chart,omitempty"`
	Title string `json:"title"`
}
type DesignerHome struct {
	Revision  int64                `json:"revision"`
	Inherited bool                 `json:"inherited"`
	Widgets   []DesignerWidget     `json:"widgets"`
	Choices   []DesignerHomeChoice `json:"choices"`
	Roles     []DesignerOption     `json:"roles"`
}
