package protocol

type RecycleQuery struct {
	Page
	Kind string `json:"kind,omitempty" in:"query" v:"max-length:32"`
}
type Recycled struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	DeletedAt int64  `json:"deletedAt"`
	Revision  int64  `json:"revision"`
}
type RecycleList struct {
	Kinds []string   `json:"kinds"`
	Items []Recycled `json:"items"`
	Total int        `json:"total"`
}
type RecycleChange struct {
	Revision int64  `json:"revision"`
	Confirm  string `json:"confirm,omitempty"`
}
