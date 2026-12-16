package domain

import (
	"errors"
	"strings"
	"time"
)

// MaxIssuePerRequest 是卡台单次发码上限。
const MaxIssuePerRequest = 200

// MaxDisablePerRequest 是卡台单次批量停用上限。
const MaxDisablePerRequest = 100

// MaxTargetStock 限制自动补货的目标库存，防止误填导致一次性大量发码。
const MaxTargetStock = 2000

var (
	ErrBindingPlanRequired    = errors.New("zovocard binding plan is required")
	ErrBindingCountryInvalid  = errors.New("zovocard binding payment country is invalid")
	ErrBindingThresholdRange  = errors.New("zovocard binding threshold must be below target stock")
	ErrBindingTargetRange     = errors.New("zovocard binding target stock is out of range")
	ErrBindingMaxPerRunRange  = errors.New("zovocard binding max per run is out of range")
	ErrBindingDailyLimitRange = errors.New("zovocard binding daily limit must be positive")
)

// Binding 把一个独角 SKU 绑定到一个卡台套餐，并携带低库存自动补货规则。
type Binding struct {
	ID                uint      `gorm:"primarykey" json:"id"`
	ProductID         uint      `gorm:"not null;uniqueIndex:idx_zovocard_binding_sku" json:"product_id"`
	SKUID             uint      `gorm:"column:sku_id;not null;default:0;uniqueIndex:idx_zovocard_binding_sku" json:"sku_id"`
	Plan              string    `gorm:"type:varchar(64);not null" json:"plan"`
	PaymentCountry    string    `gorm:"type:varchar(8);not null;default:''" json:"payment_country"`
	AutoReplenish     bool      `gorm:"not null;default:false;index" json:"auto_replenish"`
	LowStockThreshold int       `gorm:"not null;default:0" json:"low_stock_threshold"`
	TargetStock       int       `gorm:"not null;default:0" json:"target_stock"`
	MaxPerRun         int       `gorm:"not null;default:0" json:"max_per_run"`
	DailyLimit        int       `gorm:"not null;default:0" json:"daily_limit"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

func (Binding) TableName() string {
	return "zovocard_bindings"
}

// Normalize 统一套餐与地区的大小写和空白。
func (b *Binding) Normalize() {
	b.Plan = strings.TrimSpace(b.Plan)
	b.PaymentCountry = strings.ToUpper(strings.TrimSpace(b.PaymentCountry))
}

// Validate 校验套餐与补货规则；只有开启自动补货时才要求补货参数。
func (b *Binding) Validate() error {
	if b.Plan == "" {
		return ErrBindingPlanRequired
	}
	if b.PaymentCountry != "" && !isCountryCode(b.PaymentCountry) {
		return ErrBindingCountryInvalid
	}
	if !b.AutoReplenish {
		return nil
	}
	if b.TargetStock < 1 || b.TargetStock > MaxTargetStock {
		return ErrBindingTargetRange
	}
	if b.LowStockThreshold < 0 || b.LowStockThreshold >= b.TargetStock {
		return ErrBindingThresholdRange
	}
	if b.MaxPerRun < 1 || b.MaxPerRun > MaxIssuePerRequest {
		return ErrBindingMaxPerRunRange
	}
	if b.DailyLimit < 1 {
		return ErrBindingDailyLimitRange
	}
	return nil
}

// ReplenishCount 计算本轮应补货数量；issuedInWindow 是 24 小时内已发码数量。
func (b *Binding) ReplenishCount(available int64, issuedInWindow int) int {
	if !b.AutoReplenish || available >= int64(b.LowStockThreshold) {
		return 0
	}
	need := b.TargetStock - int(available)
	need = min(need, b.MaxPerRun, MaxIssuePerRequest, b.DailyLimit-issuedInWindow)
	return max(need, 0)
}

func isCountryCode(value string) bool {
	if len(value) != 2 {
		return false
	}
	for _, r := range value {
		if r < 'A' || r > 'Z' {
			return false
		}
	}
	return true
}
