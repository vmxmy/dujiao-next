package domain

import "time"

// DefaultBaseURL 是卡台生产环境站点地址（不含 /openapi/v1）。
const DefaultBaseURL = "https://zovocard.com"

// Config 是卡台 Open API 的接入配置，全站只有一行。
type Config struct {
	ID           uint      `gorm:"primarykey" json:"id"`
	BaseURL      string    `gorm:"type:varchar(255);not null" json:"base_url"`
	APIKeyCipher string    `gorm:"type:text;not null;default:''" json:"-"`
	APIKeyHint   string    `gorm:"type:varchar(32);not null;default:''" json:"api_key_hint"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`

	// CheckoutCurrency 与 CheckoutMinorPerU 把套餐的兑换原币价格折成 U；卡台 API 不提供汇率。
	CheckoutCurrency  string `gorm:"type:varchar(8);not null;default:''" json:"checkout_currency"`
	CheckoutMinorPerU int64  `gorm:"not null;default:0" json:"checkout_minor_per_u"`
}

func (Config) TableName() string {
	return "zovocard_configs"
}

// HasAPIKey 表示是否已保存 API Key。
func (c *Config) HasAPIKey() bool {
	return c != nil && c.APIKeyCipher != ""
}

// CheckoutRate 返回运营配置的汇率；未配置时返回零值，CostOf 会判为未知。
func (c *Config) CheckoutRate() CheckoutRate {
	if c == nil {
		return CheckoutRate{}
	}
	return CheckoutRate{Currency: c.CheckoutCurrency, MinorPerU: c.CheckoutMinorPerU}
}
