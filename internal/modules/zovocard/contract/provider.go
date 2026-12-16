package contract

import (
	"context"
	"fmt"
)

// Credentials 是调用卡台 Open API 所需的凭据。
type Credentials struct {
	BaseURL string
	APIKey  string
}

// Plan 是卡台可发码套餐。
type Plan struct {
	Key                 string `json:"key"`
	Label               string `json:"label"`
	Enabled             bool   `json:"enabled"`
	SortOrder           int    `json:"sort_order"`
	IsCredit            bool   `json:"is_credit"`
	ServiceFeeUSDMinor  int64  `json:"service_fee_usd_minor"`
	CheckoutCurrency    string `json:"checkout_currency"`
	CheckoutAmountMinor int64  `json:"checkout_amount_minor"`
}

// PaymentRegion 是卡台支持的兑换付款地区。
type PaymentRegion struct {
	Country  string `json:"country"`
	Currency string `json:"currency"`
}

// PlanCatalog 是卡台套餐清单。
type PlanCatalog struct {
	Plans          []Plan          `json:"plans"`
	PaymentRegions []PaymentRegion `json:"payment_regions"`
}

// Balance 是卡台账户余额（字符串原样保留卡台的小数精度）。
type Balance struct {
	Balance          string `json:"balance"`
	SpendableBalance string `json:"spendable_balance"`
}

// CDK 是卡台返回的一张码；Code 为空表示卡台只返回了前缀，不能入库。
type CDK struct {
	ID             int64
	Code           string
	Plan           string
	Status         string
	PaymentCountry string
	FeeMinor       int64
}

// CDKPage 是卡台码清单的一页。
type CDKPage struct {
	Items []CDK
	Total int
}

// ListCDKsQuery 是卡台码清单查询条件。
type ListCDKsQuery struct {
	Page     int
	PageSize int
	Status   string
	Plan     string
}

// IssueRequest 是卡台发码请求。
type IssueRequest struct {
	Plan           string
	Count          int
	PaymentCountry string
}

// Provider 是卡台 Open API 端口。
type Provider interface {
	ListPlans(ctx context.Context, creds Credentials) (*PlanCatalog, error)
	GetBalance(ctx context.Context, creds Credentials) (*Balance, error)
	ListCDKs(ctx context.Context, creds Credentials, query ListCDKsQuery) (*CDKPage, error)
	IssueCDKs(ctx context.Context, creds Credentials, request IssueRequest, idempotencyKey string) ([]CDK, error)
	// FindCDK 按卡台 CDK ID 查询单张码的当前状态（任意状态）；当前 Key 看不到时返回 nil, nil。
	FindCDK(ctx context.Context, creds Credentials, providerCDKID int64) (*CDK, error)
	// DisableCDKs 停用本账户的 unused 码，返回卡台确认已停用的 CDK ID。没出现在返回值里的 ID 视为没有停用。ids 为空时不发请求。
	DisableCDKs(ctx context.Context, creds Credentials, ids []int64) ([]int64, error)
}

// ProviderError 是卡台调用失败；Uncertain 表示请求可能已被卡台处理（超时、5xx、响应不可解析）。
type ProviderError struct {
	HTTPStatus int
	Code       int
	ErrorCode  string
	Message    string
	Uncertain  bool
}

func (e *ProviderError) Error() string {
	return fmt.Sprintf("zovocard: http=%d code=%d error_code=%s msg=%s", e.HTTPStatus, e.Code, e.ErrorCode, e.Message)
}
