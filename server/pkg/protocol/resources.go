package protocol

type ConfigQuery struct {
	Page
	Kind string `json:"kind,omitempty" in:"query" v:"in:dictionary,parameter,setting,settings" dc:"settings 包含参数与系统设置"`
	Key  string `json:"key,omitempty" in:"query" v:"max-length:63"`
}
type FileQuery struct {
	Page
	Name    string `json:"name,omitempty" in:"query" v:"max-length:128"`
	OwnerID string `json:"ownerId,omitempty" in:"query" v:"max-length:64"`
}
type LoginQuery struct {
	Page
	UserID      string `json:"userId,omitempty" in:"query" v:"max-length:64"`
	RequestID   string `json:"requestId,omitempty" in:"query" v:"max-length:64"`
	CreatedFrom int64  `json:"createdFrom,omitempty" in:"query" v:"min:0"`
	CreatedTo   int64  `json:"createdTo,omitempty" in:"query" v:"min:0"`
}
