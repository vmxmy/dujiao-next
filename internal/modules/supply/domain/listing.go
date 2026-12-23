package domain

import (
	"fmt"
	"slices"
	"time"

	cardsecretdomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
)

const (
	// DefaultDelistDays 是订阅剩余多少天以内自动下架的默认值，可按规格调整。
	DefaultDelistDays = 7
	MaxDelistDays     = 365
	// CredentialRetention 是从未售出的号关闭后凭据与付款凭证的保留期。
	CredentialRetention = 30 * 24 * time.Hour
	// ReasonExpiring 是系统临期下架写入的原因，界面按语言显示。
	ReasonExpiring = "system:expiring"
)

// 售卖状态由成品号关联的卡密行推导，不单独保存。
const (
	SaleStatusUnlisted      = "unlisted"
	SaleStatusOnSale        = "on_sale"
	SaleStatusReserved      = "reserved"
	SaleStatusPendingDelist = "pending_delist"
	SaleStatusSold          = "sold"
)

// SaleStatuses 返回全部售卖状态。
func SaleStatuses() []string {
	return []string{SaleStatusUnlisted, SaleStatusOnSale, SaleStatusReserved, SaleStatusPendingDelist, SaleStatusSold}
}

// SaleStatusOf 推导一个成品号的售卖状态；没有通过审核或已关闭的号返回空串。
func SaleStatusOf(item Item, card *cardsecretdomain.Secret, now time.Time) string {
	if item.Status != ItemStatusApproved {
		return ""
	}
	if item.CardSecretID == nil {
		return SaleStatusUnlisted
	}
	switch {
	case card == nil:
		return SaleStatusPendingDelist
	case card.Status == cardsecretdomain.StatusUsed:
		return SaleStatusSold
	case card.DeletedAt != nil || card.WithdrawRequestedAt != nil || card.SaleEnded(now):
		return SaleStatusPendingDelist
	case card.Status == cardsecretdomain.StatusReserved:
		return SaleStatusReserved
	default:
		return SaleStatusOnSale
	}
}

// SaleEndsAt 计算可售截止时间：订阅到期前 delistDays 天，或代理到期，取较早者。
func (i Item) SaleEndsAt(delistDays int) time.Time {
	endsAt := i.SubscriptionExpiresAt.AddDate(0, 0, -delistDays)
	if i.ProxyExpiresAt != nil && i.ProxyExpiresAt.Before(endsAt) {
		endsAt = *i.ProxyExpiresAt
	}
	return endsAt.UTC()
}

// CardReference 是写入卡密行的引用文本，不含任何凭据。
func (i Item) CardReference() string { return fmt.Sprintf("account-item:%d", i.ID) }

// IsClosed 表示已驳回、撤回或下架。
func (i Item) IsClosed() bool { return slices.Contains(ClosedItemStatuses(), i.Status) }

// ValidDelistDays 判断临期天数是否在允许范围内。
func ValidDelistDays(days int) bool { return days >= 0 && days <= MaxDelistDays }
