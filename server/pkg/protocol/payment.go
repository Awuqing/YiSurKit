package protocol

// PaymentChannel 只暴露可用能力。商户账号、密钥以及网关配置均留在服务器。
type PaymentChannel struct {
	Key        string   `json:"key"`
	Name       string   `json:"name"`
	Mode       string   `json:"mode"`
	Currencies []string `json:"currencies"`
	CanClose   bool     `json:"canClose"`
	Sandbox    bool     `json:"sandbox"`
}

type PaymentChannels struct {
	Items []PaymentChannel `json:"items"`
}

// NewPayment 的金额使用货币最小单位，orderNo 是业务方稳定的幂等键。
type NewPayment struct {
	OrderNo  string `json:"orderNo"`
	Provider string `json:"provider"`
	BuyerID  string `json:"buyerId,omitempty"`
	BuyerIP  string `json:"buyerIp,omitempty"`
	Subject  string `json:"subject"`
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
}

type PaymentsQuery struct {
	Offset   int    `json:"offset,omitempty" in:"query" v:"min:0"`
	Limit    int    `json:"limit,omitempty" in:"query" d:"50" v:"between:1,200"`
	Provider string `json:"provider,omitempty" in:"query" v:"max-length:32"`
	Status   string `json:"status,omitempty" in:"query" v:"max-length:24"`
	OrderNo  string `json:"orderNo,omitempty" in:"query" v:"max-length:64"`
}

type PaymentOrder struct {
	ID                string `json:"id"`
	OrderNo           string `json:"orderNo"`
	Provider          string `json:"provider"`
	BuyerID           string `json:"buyerId,omitempty"`
	Subject           string `json:"subject"`
	Amount            int64  `json:"amount"`
	Currency          string `json:"currency"`
	Status            string `json:"status"`
	Checkout          string `json:"checkout,omitempty"`
	ProviderOrder     string `json:"providerOrder,omitempty"`
	Transaction       string `json:"transaction,omitempty"`
	RefundRequestedAt int64  `json:"refundRequestedAt,omitempty"`
	RefundID          string `json:"refundId,omitempty"`
	RefundRef         string `json:"refundRef,omitempty"`
	CreatedBy         string `json:"createdBy"`
	CreatedAt         int64  `json:"createdAt"`
	UpdatedAt         int64  `json:"updatedAt"`
	Revision          int64  `json:"revision"`
}

type PaymentOrders struct {
	Items []PaymentOrder `json:"items"`
	Total int            `json:"total"`
}

type PaymentEntry struct {
	Kind      string `json:"kind"`
	Reference string `json:"reference"`
	Amount    int64  `json:"amount"`
	Currency  string `json:"currency"`
	CreatedAt int64  `json:"createdAt"`
}

type PaymentDetail struct {
	Order   PaymentOrder   `json:"order"`
	Entries []PaymentEntry `json:"entries"`
}
