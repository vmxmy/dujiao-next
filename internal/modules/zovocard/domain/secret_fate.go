package domain

import cardsecretdomain "github.com/dujiao-next/internal/modules/cardsecret/domain"

// Released 判断一条导入记录能否重新导入：只有对应卡密被软删除且从未卖出（available、无订单）时才放行。
// 记录没连卡密、卡密行不存在、仍在售或已被订单占用，都继续拦截，避免同一张码卖给两个人。
// secret 是 record.CardSecretID 指向的行（含软删除），找不到时传 nil。
func (c ImportedCDK) Released(secret *cardsecretdomain.Secret) bool {
	return c.CardSecretID != 0 &&
		secret != nil &&
		secret.DeletedAt != nil &&
		secret.Status == cardsecretdomain.StatusAvailable &&
		secret.OrderID == nil
}

// SoldUnredeemed 判断一张卡台仍为 unused 的已导入码是否已在独角售出：卡密为 reserved 或 used，无论是否软删除。
// 已删除未售与在售的卡密都不算；卡密行不存在时无从判断，也不算。
func SoldUnredeemed(secret *cardsecretdomain.Secret) bool {
	return secret != nil &&
		(secret.Status == cardsecretdomain.StatusReserved || secret.Status == cardsecretdomain.StatusUsed)
}
