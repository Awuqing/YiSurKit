package protocol

type PasswordAccountQuery struct {
	Page
	Keyword    string `json:"keyword,omitempty" in:"query" v:"max-length:64"`
	Restricted bool   `json:"restricted,omitempty" in:"query"`
}

type PasswordAccount struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Account     string `json:"account"`
	Revision    int64  `json:"revision"`
	ChangedAt   int64  `json:"changedAt"`
	LockedUntil int64  `json:"lockedUntil"`
	RequiredAt  int64  `json:"requiredAt"`
	CanReset    bool   `json:"canReset"`
}

type PasswordAccounts struct {
	Items []PasswordAccount `json:"items"`
	Total int               `json:"total"`
}
