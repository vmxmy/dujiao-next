package domain

import (
	"time"
)

const (
	StatusAvailable = "available"
	StatusReserved  = "reserved"
	StatusUsed      = "used"
)

const (
	// KindCard 是普通卡密，Secret 就是交付内容。
	KindCard = ""
	// KindAccount 是成品号的可售行，Secret 只是引用，凭据由供货模块保管。
	// 这类行只能由供货模块写入和下架，卡密管理功能不得修改、删除或导出。
	KindAccount = "account"
)

// Secret 卡密库存实体。
type Secret struct {
	ID         uint       `gorm:"primarykey" json:"id"`                                                         // 主键
	ProductID  uint       `gorm:"not null;index:idx_card_secret_reserve" json:"product_id"`                     // 商品ID
	SKUID      uint       `gorm:"column:sku_id;not null;default:0;index:idx_card_secret_reserve" json:"sku_id"` // SKU ID
	BatchID    *uint      `gorm:"index" json:"batch_id,omitempty"`                                              // 批次ID
	Secret     string     `gorm:"type:text;not null" json:"secret"`                                             // 卡密内容
	Status     string     `gorm:"not null;index:idx_card_secret_reserve" json:"status"`                         // 状态（available/used）
	Kind       string     `gorm:"type:varchar(16);not null;default:'';index" json:"kind"`                       // 内容类型（空为普通卡密，account 为成品号引用）
	OrderID    *uint      `gorm:"index" json:"order_id,omitempty"`                                              // 关联订单ID
	ReservedAt *time.Time `gorm:"index" json:"reserved_at"`                                                     // 占用时间
	UsedAt     *time.Time `gorm:"index" json:"used_at"`                                                         // 使用时间
	CreatedAt  time.Time  `gorm:"index" json:"created_at"`                                                      // 创建时间
	UpdatedAt  time.Time  `gorm:"index" json:"updated_at"`                                                      // 更新时间
	DeletedAt  *time.Time `gorm:"index" json:"-"`                                                               // 软删除时间

	SaleEndsAt          *time.Time `gorm:"index" json:"sale_ends_at,omitempty"` // 可售截止时间，到期后不可占用；普通卡密为空
	WithdrawRequestedAt *time.Time `json:"withdraw_requested_at,omitempty"`     // 占用期间收到的下架要求，释放时不回到可售

	Batch *Batch `gorm:"foreignKey:BatchID" json:"batch,omitempty"` // 批次信息
}

// SaleEnded 判断可售期限是否已过；没有期限的行永远可售。
func (s Secret) SaleEnded(now time.Time) bool {
	return s.SaleEndsAt != nil && !s.SaleEndsAt.After(now)
}

// TableName 指定表名
func (Secret) TableName() string {
	return "card_secrets"
}
