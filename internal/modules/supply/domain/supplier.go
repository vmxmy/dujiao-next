package domain

import "time"

const (
	SupplierStatusActive   = "active"
	SupplierStatusDisabled = "disabled"
)

// SupplierBuiltinSelf 标记内置的「自营」供应商。
const SupplierBuiltinSelf = "self"

// SelfSupplierName 是自营供应商的初始名称。
const SelfSupplierName = "自营"

// Supplier 是向平台供货的外部人员，或平台自营。自营不绑定用户。
type Supplier struct {
	ID         uint       `gorm:"primarykey" json:"id"`
	UserID     *uint      `gorm:"uniqueIndex" json:"user_id"`
	BuiltinKey *string    `gorm:"type:varchar(16);uniqueIndex" json:"-"`
	Name       string     `gorm:"type:varchar(100);not null" json:"name"`
	Status     string     `gorm:"type:varchar(16);not null;index" json:"status"`
	Note       string     `gorm:"type:text" json:"note"`
	CreatedBy  *uint      `json:"created_by,omitempty"`
	DisabledAt *time.Time `json:"disabled_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

func (Supplier) TableName() string { return "suppliers" }

// IsSelf 表示平台自营。
func (s Supplier) IsSelf() bool {
	return s.BuiltinKey != nil && *s.BuiltinKey == SupplierBuiltinSelf
}

// IsActive 表示可以登录控制台并供货。
func (s Supplier) IsActive() bool { return s.Status == SupplierStatusActive }

// Spec 是后台开放给供应商供货的一个 SKU，以及它对应的账号类型。
type Spec struct {
	ID              uint   `gorm:"primarykey" json:"id"`
	ProductID       uint   `gorm:"not null;index" json:"product_id"`
	SKUID           uint   `gorm:"column:sku_id;not null;uniqueIndex" json:"sku_id"`
	AccountTypeCode string `gorm:"type:varchar(32);not null" json:"account_type_code"`
	Enabled         bool   `gorm:"not null" json:"enabled"`
	// DelistDays 是订阅剩余多少天以内自动下架；为空按 DefaultDelistDays 处理。
	DelistDays *int      `json:"delist_days"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func (Spec) TableName() string { return "supply_specs" }

// DelistBeforeDays 返回生效的临期天数。
func (s Spec) DelistBeforeDays() int {
	if s.DelistDays == nil {
		return DefaultDelistDays
	}
	return *s.DelistDays
}
