package notificationadapter

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/dujiao-next/internal/constants"
	notificationcontract "github.com/dujiao-next/internal/modules/notification/contract"
	zovocardcontract "github.com/dujiao-next/internal/modules/zovocard/contract"
	zovocarddomain "github.com/dujiao-next/internal/modules/zovocard/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
)

const maxListedCodes = 10

// Notifier 把对账告警作为 exception_alert 事件投递。文案在这里按语言生成，每条都写明管理员该做什么。
type Notifier struct {
	enqueuer notificationcontract.NotificationEnqueuer
	locale   func() string
}

var _ zovocardcontract.AlertNotifier = (*Notifier)(nil)

// New 的 locale 返回通知中心的默认语言；enqueuer 为 nil 时返回 nil，对账不发告警。
func New(enqueuer notificationcontract.NotificationEnqueuer, locale func() string) zovocardcontract.AlertNotifier {
	if enqueuer == nil {
		return nil
	}
	return &Notifier{enqueuer: enqueuer, locale: locale}
}

// Notify 带 Force：冷却由 zovocard 自己维护，通知中心按载荷去重会误吞数值相同的重发。
func (n *Notifier) Notify(alert zovocardcontract.Alert) error {
	locale := n.locale()
	return n.enqueuer.Enqueue(notificationcontract.EnqueueInput{
		EventType: constants.NotificationEventExceptionAlert,
		BizType:   constants.NotificationBizTypeZovoCard,
		Locale:    locale,
		Force:     true,
		Data:      buildData(locale, alert),
	})
}

func buildData(locale string, alert zovocardcontract.Alert) jsonmap.JSON {
	text := composeAlert(locale, alert)
	return jsonmap.JSON{
		"alert_type":             text.title,
		"alert_level":            text.level,
		"alert_value":            text.value,
		"alert_threshold":        text.threshold,
		"message":                text.message,
		"affected_items_summary": text.summary,
	}
}

type alertText struct {
	title, level, value, threshold, message, summary string
}

func composeAlert(locale string, alert zovocardcontract.Alert) alertText {
	switch alert.Kind {
	case zovocarddomain.AlertDeadCodes:
		return deadCodesText(locale, alert.Dead)
	case zovocarddomain.AlertShortfall:
		return shortfallText(locale, alert.State)
	case zovocarddomain.AlertRecovered:
		return alertText{
			title:   pick(locale, "卡台余额已恢复", "卡台餘額已恢復", "ZovoCard balance recovered"),
			level:   "info",
			value:   formatU(alert.State.SpendableMinor),
			message: pick(locale, "卡台可用余额已高于待兑换负债，自动补货已恢复。", "卡台可用餘額已高於待兌換負債，自動補貨已恢復。", "The spendable balance now covers the outstanding redemption liability. Automatic restock resumed."),
		}
	default:
		return attentionText(locale, alert.State)
	}
}

func deadCodesText(locale string, dead []zovocarddomain.ImportedCDK) alertText {
	sold := 0
	lines := make([]string, 0, min(len(dead), maxListedCodes))
	for i, record := range dead {
		if !record.Withdrawn {
			sold++
		}
		if i < maxListedCodes {
			lines = append(lines, fmt.Sprintf("#%d %s %s", record.ProviderCDKID, record.DeadStatus, outcomeLabel(locale, record.Withdrawn)))
		}
	}
	level := "warning"
	if sold > 0 {
		level = "critical"
	}
	withdrawn := len(dead) - sold
	return alertText{
		title:     pick(locale, "卡台码已失效", "卡台碼已失效", "ZovoCard codes no longer redeemable"),
		level:     level,
		value:     strconv.Itoa(len(dead)),
		threshold: "1",
		message: pick(locale,
			fmt.Sprintf("%d 张在售卡台码已在卡台失效：%d 张已自动下架，%d 张已被订单占用，需要人工联系买家售后。", len(dead), withdrawn, sold),
			fmt.Sprintf("%d 張在售卡台碼已在卡台失效：%d 張已自動下架，%d 張已被訂單佔用，需要人工聯繫買家售後。", len(dead), withdrawn, sold),
			fmt.Sprintf("%d on-sale ZovoCard codes are no longer redeemable: %d were withdrawn automatically, %d are already attached to orders and need manual after-sales handling.", len(dead), withdrawn, sold)),
		summary: strings.Join(lines, "\n"),
	}
}

func shortfallText(locale string, state zovocarddomain.ReconcileState) alertText {
	lines := make([]string, 0, len(state.Plans))
	for _, plan := range state.Plans {
		if plan.Known {
			lines = append(lines, fmt.Sprintf("%s: %d x %s U", plan.Plan, plan.Unused, formatU(plan.CostMinor)))
		}
	}
	spendable, liability := formatU(state.SpendableMinor), formatU(state.LiabilityMinor)
	return alertText{
		title:     pick(locale, "卡台余额不足", "卡台餘額不足", "ZovoCard balance is short"),
		level:     "critical",
		value:     spendable,
		threshold: liability,
		message: pick(locale,
			fmt.Sprintf("卡台可用余额 %s U 低于待兑换负债 %s U，已暂停自动补货。请尽快给卡台充值，否则买家兑换时可能失败。", spendable, liability),
			fmt.Sprintf("卡台可用餘額 %s U 低於待兌換負債 %s U，已暫停自動補貨。請盡快為卡台充值，否則買家兌換時可能失敗。", spendable, liability),
			fmt.Sprintf("The spendable balance %s U is below the outstanding redemption liability %s U, so automatic restock is paused. Top up ZovoCard soon or buyers' redemptions may fail.", spendable, liability)),
		summary: strings.Join(lines, "\n"),
	}
}

func attentionText(locale string, state zovocarddomain.ReconcileState) alertText {
	var reasons []string
	if state.Solvency == zovocarddomain.SolvencyUnknown {
		reasons = append(reasons, unknownReasonText(locale, state.VerdictReason))
	}
	if state.MissingCount > 0 {
		reasons = append(reasons, pick(locale,
			fmt.Sprintf("%d 张在售的码当前 API Key 在卡台看不到，已保留在售。请检查是否更换了 API Key。", state.MissingCount),
			fmt.Sprintf("%d 張在售的碼目前 API Key 在卡台看不到，已保留在售。請檢查是否更換了 API Key。", state.MissingCount),
			fmt.Sprintf("%d on-sale codes are not visible to the current API key and were left on sale. Check whether the API key was changed.", state.MissingCount)))
	}
	if state.FailStreak >= zovocarddomain.AttentionFailStreak {
		reasons = append(reasons, pick(locale,
			fmt.Sprintf("对账已连续失败 %d 次：%s。请检查 API Key、IP 白名单与卡台连通性。", state.FailStreak, state.LastError),
			fmt.Sprintf("對帳已連續失敗 %d 次：%s。請檢查 API Key、IP 白名單與卡台連通性。", state.FailStreak, state.LastError),
			fmt.Sprintf("Reconcile failed %d times in a row: %s. Check the API key, the IP allowlist and connectivity.", state.FailStreak, state.LastError)))
	}
	return alertText{
		title:     pick(locale, "卡台对账需要处理", "卡台對帳需要處理", "ZovoCard reconcile needs attention"),
		level:     "warning",
		value:     strconv.Itoa(len(reasons)),
		threshold: "0",
		message:   strings.Join(reasons, "\n"),
	}
}

func unknownReasonText(locale, reason string) string {
	detail := strings.TrimPrefix(strings.TrimPrefix(reason, "unknown"), ":")
	switch kind, arg, _ := strings.Cut(detail, ":"); kind {
	case "rate_missing":
		return pick(locale,
			fmt.Sprintf("未配置 %s 兑 U 的汇率，无法计算兑换负债，自动补货已暂停。请在卡台配置页填写结算币种和汇率。", arg),
			fmt.Sprintf("未設定 %s 兌 U 的匯率，無法計算兌換負債，自動補貨已暫停。請在卡台設定頁填寫結算幣種和匯率。", arg),
			fmt.Sprintf("No %s to U exchange rate is configured, so the liability cannot be computed and automatic restock is paused. Set the checkout currency and rate on the ZovoCard settings page.", arg))
	case "price_missing":
		return pick(locale,
			fmt.Sprintf("套餐 %s 在卡台套餐目录里没有兑换价格，无法计算负债，自动补货已暂停。", arg),
			fmt.Sprintf("套餐 %s 在卡台套餐目錄裡沒有兌換價格，無法計算負債，自動補貨已暫停。", arg),
			fmt.Sprintf("Plan %s has no redemption price in the ZovoCard catalog, so the liability cannot be computed and automatic restock is paused.", arg))
	default:
		return pick(locale,
			"尚未成功完成一次余额核对，自动补货已暂停。请检查 API Key 与卡台连通性。",
			"尚未成功完成一次餘額核對，自動補貨已暫停。請檢查 API Key 與卡台連通性。",
			"No balance check has succeeded yet, so automatic restock is paused. Check the API key and connectivity.")
	}
}

func outcomeLabel(locale string, withdrawn bool) string {
	if withdrawn {
		return pick(locale, "已下架", "已下架", "withdrawn")
	}
	return pick(locale, "已售出", "已售出", "already sold")
}

func pick(locale, zhCN, zhTW, enUS string) string {
	switch strings.ToLower(strings.TrimSpace(locale)) {
	case "zh-tw":
		return zhTW
	case "en-us", "en":
		return enUS
	default:
		return zhCN
	}
}

func formatU(minor zovocarddomain.UMinor) string {
	sign := ""
	if minor < 0 {
		sign, minor = "-", -minor
	}
	return fmt.Sprintf("%s%d.%02d", sign, minor/100, minor%100)
}
