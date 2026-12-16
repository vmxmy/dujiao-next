package application

import (
	"time"

	zovocardcontract "github.com/dujiao-next/internal/modules/zovocard/contract"
	zovocarddomain "github.com/dujiao-next/internal/modules/zovocard/domain"
)

// ConfigView 是返回给后台的配置，不包含 API Key 明文。CheckoutMinorPerU 是 1 U 可换多少 CheckoutCurrency 最小单位。
type ConfigView struct {
	BaseURL           string     `json:"base_url"`
	HasAPIKey         bool       `json:"has_api_key"`
	APIKeyHint        string     `json:"api_key_hint"`
	CheckoutCurrency  string     `json:"checkout_currency"`
	CheckoutMinorPerU int64      `json:"checkout_minor_per_u"`
	UpdatedAt         *time.Time `json:"updated_at,omitempty"`
}

// SaveConfigInput 保存配置；APIKey 为空表示保留原值。
type SaveConfigInput struct {
	BaseURL           string `json:"base_url"`
	APIKey            string `json:"api_key"`
	CheckoutCurrency  string `json:"checkout_currency"`
	CheckoutMinorPerU int64  `json:"checkout_minor_per_u"`
}

// ConnectionCheck 是「测试连接」的结果。
type ConnectionCheck struct {
	PlanCount int                       `json:"plan_count"`
	Balance   *zovocardcontract.Balance `json:"balance"`
}

// BindingInput 创建或更新 SKU 绑定。
type BindingInput struct {
	ProductID         uint   `json:"product_id"`
	SKUID             uint   `json:"sku_id"`
	Plan              string `json:"plan"`
	PaymentCountry    string `json:"payment_country"`
	AutoReplenish     bool   `json:"auto_replenish"`
	LowStockThreshold int    `json:"low_stock_threshold"`
	TargetStock       int    `json:"target_stock"`
	MaxPerRun         int    `json:"max_per_run"`
	DailyLimit        int    `json:"daily_limit"`
}

// BindingView 是绑定加上当前可用库存。
type BindingView struct {
	ID                uint      `json:"id"`
	ProductID         uint      `json:"product_id"`
	SKUID             uint      `json:"sku_id"`
	Plan              string    `json:"plan"`
	PaymentCountry    string    `json:"payment_country"`
	AutoReplenish     bool      `json:"auto_replenish"`
	LowStockThreshold int       `json:"low_stock_threshold"`
	TargetStock       int       `json:"target_stock"`
	MaxPerRun         int       `json:"max_per_run"`
	DailyLimit        int       `json:"daily_limit"`
	AvailableStock    int64     `json:"available_stock"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// SyncInput 同步卡台上已有的 unused 码；Limit 为本次最多入库张数。
type SyncInput struct {
	BindingID uint
	Limit     int
	AdminID   uint
}

// IssueInput 向卡台新发码并入库。
type IssueInput struct {
	BindingID uint
	Count     int
	AdminID   uint
}

type DeadCodeView struct {
	ProviderCDKID int64      `json:"provider_cdk_id"`
	Plan          string     `json:"plan"`
	ProductID     uint       `json:"product_id"`
	SKUID         uint       `json:"sku_id"`
	CardSecretID  uint       `json:"card_secret_id"`
	DeadStatus    string     `json:"dead_status"`
	DeadAt        *time.Time `json:"dead_at"`
	Withdrawn     bool       `json:"withdrawn"`
}

type ReconcileView struct {
	State         *zovocarddomain.ReconcileState `json:"state"` // nil 表示从未对账
	RestockPermit zovocarddomain.RestockPermit   `json:"restock_permit"`
	Stale         bool                           `json:"stale"`
	DeadCodes     []DeadCodeView                 `json:"dead_codes"`
}

// DisableInput 把绑定 SKU 最近入库的在售卡台码下架并到卡台停用；Count 为本次最多处理张数。
type DisableInput struct {
	BindingID uint
	Count     int
	AdminID   uint
}

const (
	DisableOutcomeNone      = "none"      // 没有下架任何码，没有调用停用接口
	DisableOutcomeAnswered  = "answered"  // 卡台已答复；Disabled 是它确认停用的张数
	DisableOutcomeRejected  = "rejected"  // 卡台拒绝了整个请求；已下架的码在卡台仍未停用
	DisableOutcomeUncertain = "uncertain" // 卡台没有给出可用的答复；已下架的码在卡台状态不明
)

// DisableResult 是「下架并停用」的结果。Withdrawn 可以比 Requested 少。
type DisableResult struct {
	Requested       int     `json:"requested"`
	Withdrawn       int     `json:"withdrawn"`
	Disabled        int     `json:"disabled"`
	NotDisabledIDs  []int64 `json:"not_disabled_ids"` // 已下架但卡台没有确认停用的卡台 CDK ID，升序；没有时是空数组不是 null
	Outcome         string  `json:"outcome"`
	ProviderMessage string  `json:"provider_message"` // 仅 rejected：卡台给的原因
}
