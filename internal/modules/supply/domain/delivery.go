package domain

import (
	"time"

	"github.com/dujiao-next/internal/shared/money"

	"github.com/shopspring/decimal"
)

const (
	DeliveryStatusActive   = "active"
	DeliveryStatusReplaced = "replaced"
	DeliveryStatusRefunded = "refunded"
)

const (
	// RefundKindWarranty 是质保内退款：该号不付供应商货款。
	RefundKindWarranty = "warranty"
	// RefundKindGoodwill 是质保外的客情退款：由平台承担，供应商货款照付。
	RefundKindGoodwill = "goodwill"
	// RefundKindPrior 是引入本流程之前已全额退款的订单，无法区分类型，不产生应结。
	RefundKindPrior = "prior"
)

// WarrantyPeriod 是首次登录质保时长，从交付时刻起算；交付满这一时长后才计入应结。
const WarrantyPeriod = 24 * time.Hour

// Delivery 是一个成品号的一次交付。售后、换号、退款都先锁定它，同一个号的处理因此只有一个结果。
type Delivery struct {
	ID uint `gorm:"primarykey"`
	// OrderID 是直接持有该号的（子）订单。
	OrderID      uint `gorm:"not null;index"`
	ItemID       uint `gorm:"not null;uniqueIndex"`
	CardSecretID uint `gorm:"not null;uniqueIndex"`
	SupplierID   uint `gorm:"not null;index"`
	// PaidAmount 是买家为这个号实付的金额：订单实付按数量分摊到分，全部号相加等于订单实付。
	PaidAmount  money.Amount `gorm:"type:decimal(20,2);not null"`
	Status      string       `gorm:"type:varchar(16);not null;index"`
	RefundKind  string       `gorm:"type:varchar(16);not null;default:''"`
	DeliveredAt time.Time    `gorm:"not null;index"`
	// ReplacesID 指向被换掉的原始号；唯一索引保证每个原始号最多换一次。
	ReplacesID *uint `gorm:"uniqueIndex"`
	// RedeliveredBy 与 RedeliverReason 只在后台重新交付时填写。
	RedeliveredBy   *uint
	RedeliverReason string `gorm:"type:text"`
	ClosedAt        *time.Time
	CreatedAt       time.Time `gorm:"not null"`
	UpdatedAt       time.Time
}

func (Delivery) TableName() string { return "account_deliveries" }

// InWarranty 判断买家首次联系时间是否在质保内。
func (d Delivery) InWarranty(firstContactAt time.Time) bool {
	return !firstContactAt.After(d.DeliveredAt.Add(WarrantyPeriod))
}

// SplitPaid 把实付金额按数量分摊到分，除不尽的部分逐分加给排在前面的号，合计始终等于 total。
func SplitPaid(total money.Amount, count int) []money.Amount {
	if count <= 0 {
		return nil
	}
	cent := decimal.New(1, -2)
	size := decimal.NewFromInt(int64(count))
	share := total.Div(size).RoundDown(2)
	remainder := total.Sub(share.Mul(size))
	shares := make([]money.Amount, 0, count)
	for range count {
		amount := share
		if remainder.IsPositive() {
			amount = amount.Add(cent)
			remainder = remainder.Sub(cent)
		}
		shares = append(shares, money.FromDecimal(amount))
	}
	return shares
}

const (
	AfterSaleStatusOpen     = "open"
	AfterSaleStatusReplaced = "replaced"
	AfterSaleStatusRefunded = "refunded"
	AfterSaleStatusRejected = "rejected"
)

// AfterSaleStatuses 返回全部售后状态。
func AfterSaleStatuses() []string {
	return []string{AfterSaleStatusOpen, AfterSaleStatusReplaced, AfterSaleStatusRefunded, AfterSaleStatusRejected}
}

// MaxScreenshots 是一次售后登记最多附带的截图数量。
const MaxScreenshots = 5

// AfterSale 是客服对订单中某一个号的一次售后登记。
type AfterSale struct {
	ID         uint `gorm:"primarykey"`
	DeliveryID uint `gorm:"not null;index"`
	// OpenDeliveryID 只在处理中时等于 DeliveryID；唯一索引保证一个号同时只有一条处理中的售后。
	OpenDeliveryID *uint     `gorm:"uniqueIndex"`
	OrderID        uint      `gorm:"not null;index"`
	ItemID         uint      `gorm:"not null;index"`
	FirstContactAt time.Time `gorm:"not null"`
	InWarranty     bool      `gorm:"not null"`
	Reason         string    `gorm:"type:text;not null"`
	Status         string    `gorm:"type:varchar(16);not null;index"`
	CreatedBy      uint      `gorm:"not null"`
	CreatedAt      time.Time `gorm:"not null;index"`

	Resolution            string `gorm:"type:text"`
	ResolvedBy            *uint
	ResolvedAt            *time.Time
	ReplacementDeliveryID *uint
	RefundKind            string        `gorm:"type:varchar(16);not null;default:''"`
	RefundAmount          *money.Amount `gorm:"type:decimal(20,2)"`
	RefundRecordID        *uint
}

func (AfterSale) TableName() string { return "account_after_sales" }

// Screenshot 是一张加密保存的售后截图，不记录原始文件名。
type Screenshot struct {
	ID            uint      `gorm:"primarykey"`
	AfterSaleID   uint      `gorm:"not null;index"`
	ContentType   string    `gorm:"type:varchar(64);not null"`
	Size          int       `gorm:"not null"`
	ContentCipher []byte    `gorm:"not null"`
	CreatedAt     time.Time `gorm:"not null"`
}

func (Screenshot) TableName() string { return "account_after_sale_screenshots" }
