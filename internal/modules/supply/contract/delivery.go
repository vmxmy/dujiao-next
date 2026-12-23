package contract

// DeliveredAccount 是交付给买家的一个成品号；Reference 是关联的卡密行 ID。
type DeliveredAccount struct {
	Reference   uint              `json:"-"`
	AccountType map[string]string `json:"account_type"`
	Fields      []DeliveredField  `json:"fields"`
}

// DeliveredField 是买家页面逐项显示的一个字段。Sensitive 的字段默认遮挡。
type DeliveredField struct {
	Key       string            `json:"key"`
	Type      string            `json:"type"`
	Labels    map[string]string `json:"labels"`
	Value     string            `json:"value"`
	Sensitive bool              `json:"sensitive"`
}

// MaskedAccount 是后台订单页看到的成品号，只含打码内容。
type MaskedAccount struct {
	Reference   uint              `json:"-"`
	ItemID      uint              `json:"item_id"`
	AccountType map[string]string `json:"account_type"`
	Fields      []MaskedField     `json:"fields"`
}

type MaskedField struct {
	Key    string            `json:"key"`
	Labels map[string]string `json:"labels"`
	Value  string            `json:"value"`
}
