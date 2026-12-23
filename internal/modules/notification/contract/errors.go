package contract

import (
	"errors"

	settingsmessaging "github.com/dujiao-next/internal/modules/settings/schema/messaging"
)

var (
	ErrConfigInvalid = settingsmessaging.ErrNotificationConfigInvalid
	ErrSendFailed    = errors.New("notification send failed")
	// ErrDeliveryStopped 表示重试期间场景、渠道或收件人已被管理员关闭或移除，不再发送。
	ErrDeliveryStopped = errors.New("notification delivery stopped: scene, channel or recipient no longer enabled")
	// ErrDeliveryInterrupted 是最后一次发送开始前写入的占位原因，留存即表示进程在发送中途退出、结果未知。
	ErrDeliveryInterrupted    = errors.New("notification delivery interrupted during the last attempt, result unknown")
	ErrEventInvalid           = errors.New("notification event invalid")
	ErrInvalidEmail           = errors.New("invalid email")
	ErrEmailServiceDisabled   = errors.New("email service disabled")
	ErrEmailNotConfigured     = errors.New("email service not configured")
	ErrEmailRecipientRejected = errors.New("email recipient rejected")
)
