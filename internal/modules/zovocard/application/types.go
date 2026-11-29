package application

import (
	"time"

	zovocardcontract "github.com/dujiao-next/internal/modules/zovocard/contract"
)

// ConfigView 是返回给后台的配置，不包含 API Key 明文。
type ConfigView struct {
	BaseURL    string     `json:"base_url"`
	HasAPIKey  bool       `json:"has_api_key"`
	APIKeyHint string     `json:"api_key_hint"`
	UpdatedAt  *time.Time `json:"updated_at,omitempty"`
}

// SaveConfigInput 保存配置；APIKey 为空表示保留原值。
type SaveConfigInput struct {
	BaseURL string `json:"base_url"`
	APIKey  string `json:"api_key"`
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
