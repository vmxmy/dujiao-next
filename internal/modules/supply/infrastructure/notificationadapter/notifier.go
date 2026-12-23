package notificationadapter

import (
	"fmt"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/i18n"
	notificationcontract "github.com/dujiao-next/internal/modules/notification/contract"
	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	"github.com/dujiao-next/internal/shared/jsonmap"
)

// Notifier 把凭据无法读取与交付被扣住的告警作为 exception_alert 事件投递；内容只有编号，不含凭据。
type Notifier struct {
	enqueuer notificationcontract.NotificationEnqueuer
	locale   func() string
}

var _ supplycontract.AlertNotifier = (*Notifier)(nil)

// New 的 locale 返回通知中心的默认语言。
func New(enqueuer notificationcontract.NotificationEnqueuer, locale func() string) *Notifier {
	return &Notifier{enqueuer: enqueuer, locale: locale}
}

// NotifyCredentialsUnavailable 不带 Force：交付重试与买家刷新会反复触发，由通知中心按内容去重。
func (n *Notifier) NotifyCredentialsUnavailable(cardSecretIDs []uint) error {
	return n.alert("notification.supply_credentials", len(cardSecretIDs), fmt.Sprintf("card_secret_id: %v", cardSecretIDs))
}

// NotifyDeliveryHeld 只在订单首次被扣住时调用。
func (n *Notifier) NotifyDeliveryHeld(orderNo string) error {
	return n.alert("notification.supply_delivery_held", 1, orderNo)
}

func (n *Notifier) alert(keyPrefix string, affected int, summary string) error {
	locale := n.locale()
	return n.enqueuer.Enqueue(notificationcontract.EnqueueInput{
		EventType: constants.NotificationEventExceptionAlert,
		BizType:   constants.NotificationBizTypeSupply,
		Locale:    locale,
		Data: jsonmap.JSON{
			"alert_type":             i18n.T(locale, keyPrefix+"_title"),
			"alert_level":            "critical",
			"alert_value":            fmt.Sprint(affected),
			"alert_threshold":        "0",
			"message":                i18n.T(locale, keyPrefix+"_message"),
			"affected_items_summary": summary,
		},
	})
}
