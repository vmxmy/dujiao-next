package domain

import (
	"encoding/json"
	"sort"
	"strings"
	"time"
)

// UMinor 是 U 的最小单位（1 U = 100）。它与卡台结算币种金额是不同类型，编译期禁止直接相加。
type UMinor int64

// CheckoutPrice 是套餐在兑换时扣款的原币价格，单位是 Currency 的最小单位。
// Currency 为空表示目录没有标价，JSON 序列化为 null。
type CheckoutPrice struct {
	Currency    string `json:"currency"`
	AmountMinor int64  `json:"amount_minor"`
}

func (p CheckoutPrice) MarshalJSON() ([]byte, error) {
	if p.Currency == "" {
		return []byte("null"), nil
	}
	type raw CheckoutPrice
	return json.Marshal(raw(p))
}

// CheckoutRate 是运营维护的唯一汇率：1 U 可换多少 Currency 最小单位（58.20 PHP/U 记为 5820）。
type CheckoutRate struct {
	Currency  string
	MinorPerU int64
}

const usdCurrency = "USD"

// CostOf 把原币价格折成 U 分，向上取整（负债宁高勿低）。
// U 与 USD 等值，USD 价格不需要汇率；其它币种缺汇率或币种不符时 ok 为 false。
func (r CheckoutRate) CostOf(price CheckoutPrice) (cost UMinor, ok bool) {
	if price.Currency == "" || price.AmountMinor < 0 {
		return 0, false
	}
	if price.Currency == usdCurrency {
		return UMinor(price.AmountMinor), true
	}
	if r.MinorPerU <= 0 || r.Currency != price.Currency {
		return 0, false
	}
	return UMinor((price.AmountMinor*100 + r.MinorPerU - 1) / r.MinorPerU), true
}

const (
	SolvencyOK      = "ok"
	SolvencyShort   = "short"   // 可用余额 < 待兑换负债
	SolvencyUnknown = "unknown" // 已知负债未超过余额，但有套餐折不出 U 成本
)

type PlanStock struct {
	Unused         int
	ImportedUnused int // 其中已导入独角库存的张数
}

type PlanLiability struct {
	Plan           string        `json:"plan"`
	Unused         int           `json:"unused"`
	ImportedUnused int           `json:"imported_unused"`
	Price          CheckoutPrice `json:"price"`
	CostMinor      UMinor        `json:"cost_minor"`
	Known          bool          `json:"known"`
	LiabilityMinor UMinor        `json:"liability_minor"`
}

// Solvency 是一次余额与负债核对的结论。Liability 只含成本已知的套餐，是真实负债的下界。
type Solvency struct {
	Status    string
	Detail    string // 仅 SolvencyUnknown 使用，如 rate_missing:PHP
	Spendable UMinor
	Liability UMinor
	Plans     []PlanLiability
}

// Reason 返回写入 ReconcileState.VerdictReason 的原因，与 RestockPermit.Reason 同一套词汇。
func (s Solvency) Reason() string {
	switch s.Status {
	case SolvencyUnknown:
		if s.Detail == "" {
			return SolvencyUnknown
		}
		return SolvencyUnknown + ":" + s.Detail
	default:
		return s.Status
	}
}

// AssessSolvency 负债 = Σ 卡台 unused 张数[plan] × 单张兑换成本[plan]。
// 已知负债已超过余额时即使有未知套餐也判 short（未知套餐只会让负债更大）。
func AssessSolvency(stock map[string]PlanStock, prices map[string]CheckoutPrice, rate CheckoutRate, spendable UMinor) Solvency {
	plans := make([]string, 0, len(stock))
	for plan := range stock {
		plans = append(plans, plan)
	}
	sort.Strings(plans)

	result := Solvency{Spendable: spendable, Plans: make([]PlanLiability, 0, len(plans))}
	for _, plan := range plans {
		count := stock[plan]
		price := prices[plan]
		row := PlanLiability{Plan: plan, Unused: count.Unused, ImportedUnused: count.ImportedUnused, Price: price}
		if cost, ok := rate.CostOf(price); ok {
			row.CostMinor = cost
			row.Known = true
			row.LiabilityMinor = cost * UMinor(count.Unused)
			result.Liability += row.LiabilityMinor
		} else if result.Detail == "" {
			result.Detail = unknownDetail(plan, price)
		}
		result.Plans = append(result.Plans, row)
	}

	switch {
	case result.Liability > spendable:
		result.Status = SolvencyShort
		result.Detail = ""
	case result.Detail != "":
		result.Status = SolvencyUnknown
	default:
		result.Status = SolvencyOK
	}
	return result
}

func unknownDetail(plan string, price CheckoutPrice) string {
	if price.Currency == "" {
		return "price_missing:" + plan
	}
	return "rate_missing:" + price.Currency
}

// HeldCode 是独角仍在售（available 且未软删）的一张卡台码。
type HeldCode struct {
	CardSecretID  uint
	ProviderCDKID int64
}

// DeadCode 是下架的唯一入参。字段不导出，只能由 ConfirmDead 构造：
// 卡台看不到这张码、扫描不完整、换了 API Key，都造不出 DeadCode，因此不可能触发下架。
type DeadCode struct {
	held   HeldCode
	status string
}

func (d DeadCode) Held() HeldCode { return d.held }
func (d DeadCode) Status() string { return d.status }

// ConfirmDead 只在卡台对同一个 CDK ID 明确返回已知的非 unused 状态时成立；
// unused、空串和不认识的状态都不下架。
func ConfirmDead(held HeldCode, observedID int64, observedStatus string) (DeadCode, bool) {
	if observedID != held.ProviderCDKID {
		return DeadCode{}, false
	}
	switch observedStatus {
	case "reserved", "consumed", "review", "frozen", "disabled":
		return DeadCode{held: held, status: observedStatus}, true
	default:
		return DeadCode{}, false
	}
}

const (
	AlertDeadCodes = "dead_codes" // 事件型：每张失效码只通知一次
	AlertShortfall = "shortfall"  // 状态型：余额不足
	AlertAttention = "attention"  // 状态型：需要人工处理
	AlertRecovered = "recovered"  // 一次性：余额不足已解除

	ConditionAlertCooldown = 6 * time.Hour
	// AttentionFailStreak 是连续失败多少次后发 attention。
	AttentionFailStreak = 3
	// PermitFreshness 内没有成功的核对，自动补货暂停。
	PermitFreshness = 30 * time.Minute
)

// ReconcileState 是全站唯一一行（ID 恒为 1），只有对账运行会写它。
// HeldCount 到 Plans 随运行推进；失败的运行只更新 LastRunAt、LastError、FailStreak。
// 余额与负债字段连同 SucceededAt 仅在核对成功时更新，SucceededAt 是该次扫描的起点，
// 用来圈定「快照之后新发的码」。冷却时间戳落库而不放 Redis：Redis 关闭时 cache.SetNX 恒为 true。
type ReconcileState struct {
	ID                  uint            `gorm:"primarykey" json:"-"`
	LastRunAt           *time.Time      `json:"last_run_at"`
	SucceededAt         *time.Time      `json:"succeeded_at"`
	LastError           string          `gorm:"type:text" json:"last_error"`
	FailStreak          int             `gorm:"not null;default:0" json:"fail_streak"`
	HeldCount           int             `gorm:"not null;default:0" json:"held_count"`
	UnlinkedCount       int             `gorm:"not null;default:0" json:"unlinked_count"`        // 没有 CardSecretID 关联的旧数据
	MissingCount        int             `gorm:"not null;default:0" json:"missing_count"`         // 当前 Key 看不到，未下架
	UnverifiedCount     int             `gorm:"not null;default:0" json:"unverified_count"`      // 超出单轮核实上限或核实中断
	WithdrawnCount      int             `gorm:"not null;default:0" json:"withdrawn_count"`       // 本轮下架张数
	SoldDeadCount       int             `gorm:"not null;default:0" json:"sold_dead_count"`       // 本轮发现已失效但已被订单占用
	SoldUnredeemedCount int             `gorm:"not null;default:0" json:"sold_unredeemed_count"` // 已售出但卡台仍是 unused
	Solvency            string          `gorm:"type:varchar(16);not null;default:''" json:"solvency"`
	VerdictReason       string          `gorm:"type:varchar(128);not null;default:''" json:"verdict_reason"`
	SpendableMinor      UMinor          `gorm:"not null;default:0" json:"spendable_minor"`
	LiabilityMinor      UMinor          `gorm:"not null;default:0" json:"liability_minor"`
	Plans               []PlanLiability `gorm:"serializer:json;type:text" json:"plans"`
	ConfirmCursor       int64           `gorm:"not null;default:0" json:"-"`
	ShortfallAlertedAt  *time.Time      `json:"-"`
	AttentionAlertedAt  *time.Time      `json:"-"`
	DeadNotifiedThrough *time.Time      `json:"-"` // dead_at 水位线：之后的失效码尚未通知
	UpdatedAt           time.Time       `json:"updated_at"`
}

func (ReconcileState) TableName() string {
	return "zovocard_reconcile_states"
}

type RestockPermit struct {
	Allowed bool   `json:"allowed"`
	Reason  string `json:"reason"` // ok | never | stale | short | unknown:<detail>
}

func (s *ReconcileState) IsStale(now time.Time) bool {
	return s.SucceededAt == nil || now.Sub(*s.SucceededAt) > PermitFreshness
}

// Permit 是「能否自动发新码」的唯一事实来源，没有第二个暂停开关。
func (s *ReconcileState) Permit(now time.Time) RestockPermit {
	switch {
	case s == nil || s.SucceededAt == nil:
		return RestockPermit{Reason: "never"}
	case s.IsStale(now):
		return RestockPermit{Reason: "stale"}
	case s.Solvency == SolvencyOK:
		return RestockPermit{Allowed: true, Reason: SolvencyOK}
	case s.Solvency == SolvencyShort:
		return RestockPermit{Reason: SolvencyShort}
	default:
		return RestockPermit{Reason: s.unknownReason()}
	}
}

func (s *ReconcileState) unknownReason() string {
	if strings.HasPrefix(s.VerdictReason, SolvencyUnknown) {
		return s.VerdictReason
	}
	return SolvencyUnknown
}

// Headroom 是快照时刻的可用余额扣掉已知负债和快照之后新发码成本后的余量。
func (s *ReconcileState) Headroom(pendingIssueCost UMinor) UMinor {
	return s.SpendableMinor - s.LiabilityMinor - pendingIssueCost
}

// IssuableWithin 返回余量最多还能发多少张单张成本为 perCode 的新码；成本未知（<=0）时一张都不发。
func IssuableWithin(headroom, perCode UMinor) int {
	if headroom <= 0 || perCode <= 0 {
		return 0
	}
	return int(headroom / perCode)
}

func needsAttention(s ReconcileState) bool {
	return s.Solvency == SolvencyUnknown || s.MissingCount > 0 || s.FailStreak >= AttentionFailStreak
}

// DueConditionAlerts 比较上一状态与本轮状态，给出本轮该发的状态型告警：
// 状态翻转立即发，持续期间每 ConditionAlertCooldown 重发；短缺解除时发一次 recovered。
// next 的 *AlertedAt 应已从 prev 带入。
func DueConditionAlerts(prev *ReconcileState, next ReconcileState, now time.Time) []string {
	var due []string
	if next.Solvency == SolvencyShort && alertDue(prev != nil && prev.Solvency == SolvencyShort, next.ShortfallAlertedAt, now) {
		due = append(due, AlertShortfall)
	}
	if needsAttention(next) && alertDue(prev != nil && needsAttention(*prev), next.AttentionAlertedAt, now) {
		due = append(due, AlertAttention)
	}
	if prev != nil && prev.Solvency == SolvencyShort && next.Solvency == SolvencyOK {
		due = append(due, AlertRecovered)
	}
	return due
}

func alertDue(wasActive bool, alertedAt *time.Time, now time.Time) bool {
	return !wasActive || alertedAt == nil || now.Sub(*alertedAt) >= ConditionAlertCooldown
}
