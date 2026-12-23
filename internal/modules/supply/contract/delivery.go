package contract

import (
	"time"

	"github.com/dujiao-next/internal/shared/money"
)

// DeliveryInput 描述一次交付。Redelivery 非空表示由后台重新交付。
type DeliveryInput struct {
	OrderID       uint
	CardSecretIDs []uint
	PaidAmount    money.Amount
	At            time.Time
	Redelivery    *Redelivery
	// SwappedItems 把改发的卡密行对应到被拦下的违规号。
	SwappedItems map[uint]uint
}

// Redelivery 记录谁因为什么原因重新交付。
type Redelivery struct {
	AdminID uint
	Reason  string
}

// HeldOrder 是一个已付款但交付被扣住的（子）订单。
type HeldOrder struct {
	OrderID uint   `json:"order_id"`
	Reason  string `json:"reason"`
}

// DeliveredAccount 是买家看到的一个成品号。已更换或已退款的号只有状态，Fields 为空。
type DeliveredAccount struct {
	Status      string            `json:"status"`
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
	DeliveryID uint `json:"delivery_id"`
	ItemID     uint `json:"item_id"`
	// ReplacesDeliveryID 非空表示这是换上的新号。
	ReplacesDeliveryID *uint `json:"replaces_delivery_id"`
	// SwappedItemID 非空表示交付时拦下了违规号，改发了这个号。
	SwappedItemID   *uint             `json:"swapped_item_id"`
	OpenAfterSaleID uint              `json:"open_after_sale_id"`
	Status          string            `json:"status"`
	RefundKind      string            `json:"refund_kind"`
	DeliveredAt     time.Time         `json:"delivered_at"`
	WarrantyEndsAt  time.Time         `json:"warranty_ends_at"`
	PaidAmount      money.Amount      `json:"paid_amount"`
	AccountType     map[string]string `json:"account_type"`
	Fields          []MaskedField     `json:"fields"`
}

type MaskedField struct {
	Key    string            `json:"key"`
	Labels map[string]string `json:"labels"`
	Value  string            `json:"value"`
}
