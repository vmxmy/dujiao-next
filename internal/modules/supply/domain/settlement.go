package domain

import (
	"slices"
	"time"

	"github.com/dujiao-next/internal/shared/money"

	"github.com/shopspring/decimal"
)

const (
	ViolationStolenAccount = "stolen_account"
	ViolationStolenPayment = "stolen_payment"
	ViolationFakeProof     = "fake_proof"
)

// ViolationKinds 返回全部违规类型：盗号、盗刷、虚假凭证。
func ViolationKinds() []string {
	return []string{ViolationStolenAccount, ViolationStolenPayment, ViolationFakeProof}
}

// Violation 是后台查实的一次违规。撤销只补写撤销信息，不删除记录；撤销后可以重新标记。
type Violation struct {
	ID     uint `gorm:"primarykey" json:"id"`
	ItemID uint `gorm:"not null;index" json:"item_id"`
	// ActiveItemID 只在违规有效时等于 ItemID；唯一索引保证一个号同时最多一条有效违规。
	ActiveItemID *uint  `gorm:"uniqueIndex" json:"-"`
	SupplierID   uint   `gorm:"not null;index" json:"supplier_id"`
	Kind         string `gorm:"type:varchar(32);not null" json:"kind"`
	// Reason 供应商可见；Basis 是只给后台看的依据。
	Reason    string    `gorm:"type:text;not null" json:"reason"`
	Basis     string    `gorm:"type:text;not null" json:"basis"`
	AdminID   uint      `gorm:"not null" json:"admin_id"`
	CreatedAt time.Time `gorm:"not null" json:"created_at"`

	RevokedBy    *uint      `json:"revoked_by"`
	RevokedAt    *time.Time `json:"revoked_at"`
	RevokeReason string     `gorm:"type:text" json:"revoke_reason"`
}

func (Violation) TableName() string { return "account_violations" }

// Payable 是一条应结，写入后不修改；是否已付、作废或转为欠款都由流水推导。
// DeliveryID 的唯一索引保证一次交付最多产生一条应结。
type Payable struct {
	ID         uint         `gorm:"primarykey"`
	SupplierID uint         `gorm:"not null;index"`
	DeliveryID uint         `gorm:"not null;uniqueIndex"`
	ItemID     uint         `gorm:"not null;uniqueIndex"`
	Amount     money.Amount `gorm:"type:decimal(20,2);not null"`
	CreatedAt  time.Time    `gorm:"not null;index"`
}

func (Payable) TableName() string { return "supply_payables" }

// 流水类型。payable 余额是待付货款，debt 余额是供应商欠平台的款；两者都等于对应变动之和。
const (
	EntryPayable         = "payable"
	EntryVoid            = "void"
	EntryVoidRevoke      = "void_revoke"
	EntryDebt            = "debt"
	EntryDebtRevoke      = "debt_revoke"
	EntryPayment         = "payment"
	EntryOffset          = "offset"
	EntryPaymentReversal = "payment_reversal"
	EntryOffsetReversal  = "offset_reversal"
)

const (
	// CauseAfterSale 表示因质保内售后而作废或记欠款。
	CauseAfterSale = "after_sale"
	// CauseViolation 表示因查实违规而作废或记欠款。
	CauseViolation = "violation"
)

// LedgerEntry 是供应商往来的一条流水，只追加，不修改也不删除。
type LedgerEntry struct {
	ID           uint         `gorm:"primarykey"`
	SupplierID   uint         `gorm:"not null;index"`
	Kind         string       `gorm:"type:varchar(32);not null"`
	PayableDelta money.Amount `gorm:"type:decimal(20,2);not null"`
	DebtDelta    money.Amount `gorm:"type:decimal(20,2);not null"`
	PayableID    *uint        `gorm:"index"`
	PaymentID    *uint        `gorm:"index"`
	Cause        string       `gorm:"type:varchar(16);not null;default:''"`
	Reason       string       `gorm:"type:text"`
	// AdminID 为空表示系统自动写入。
	AdminID   *uint
	CreatedAt time.Time `gorm:"not null;index"`
}

func (LedgerEntry) TableName() string { return "supply_ledger_entries" }

const (
	PaymentMethodBank   = "bank_transfer"
	PaymentMethodAlipay = "alipay"
	PaymentMethodWechat = "wechat"
	PaymentMethodCrypto = "crypto"
	PaymentMethodOther  = "other"
	// PaymentMethodOffset 表示全部由欠款抵扣，没有实际付款。
	PaymentMethodOffset = "offset"
)

// PaymentMethods 返回财务可以选择的付款方式。
func PaymentMethods() []string {
	return []string{PaymentMethodBank, PaymentMethodAlipay, PaymentMethodWechat, PaymentMethodCrypto, PaymentMethodOther}
}

// Payment 是一次线下付款登记，或对它的冲正；登记后不修改。
type Payment struct {
	ID         uint `gorm:"primarykey"`
	SupplierID uint `gorm:"not null;index"`
	// ReversesID 非空表示这是一条冲正；唯一索引保证每笔付款最多冲正一次。
	ReversesID *uint `gorm:"uniqueIndex"`
	// GrossAmount 是所选应结合计，OffsetAmount 是抵扣的欠款，PaidAmount 是实际付款，三者满足 Paid = Gross - Offset。
	GrossAmount  money.Amount `gorm:"type:decimal(20,2);not null"`
	OffsetAmount money.Amount `gorm:"type:decimal(20,2);not null"`
	PaidAmount   money.Amount `gorm:"type:decimal(20,2);not null"`
	Method       string       `gorm:"type:varchar(32);not null"`
	Reference    string       `gorm:"type:varchar(128);not null;default:''"`
	PaidAt       time.Time    `gorm:"not null"`
	Reason       string       `gorm:"type:text"`
	AdminID      uint         `gorm:"not null"`
	CreatedAt    time.Time    `gorm:"not null;index"`
}

func (Payment) TableName() string { return "supply_payments" }

// PaymentItem 关联一笔付款与它结清的应结。
type PaymentItem struct {
	ID        uint `gorm:"primarykey"`
	PaymentID uint `gorm:"not null;uniqueIndex:idx_supply_payment_item"`
	PayableID uint `gorm:"not null;uniqueIndex:idx_supply_payment_item;index"`
}

func (PaymentItem) TableName() string { return "supply_payment_items" }

const (
	PayableStatusUnpaid = "unpaid"
	PayableStatusPaid   = "paid"
	PayableStatusVoided = "voided"
	// PayableStatusOwed 表示货款已付，之后转为欠款。
	PayableStatusOwed = "owed"
)

// PayableStatuses 返回全部应结状态。
func PayableStatuses() []string {
	return []string{PayableStatusUnpaid, PayableStatusPaid, PayableStatusVoided, PayableStatusOwed}
}

// PayableState 是由流水推导出的一条应结的当前情况。
type PayableState struct {
	Payable
	Paid   bool
	Voided bool
	Owed   bool
	// Cause、Reason 与 WithdrawnAt 取自仍然有效的作废或欠款流水。
	Cause       string
	Reason      string
	WithdrawnAt *time.Time
}

// DerivePayable 按时间顺序的流水推导应结状态；paid 表示它在一笔未冲正的付款里。
func DerivePayable(payable Payable, entries []LedgerEntry, paid bool) PayableState {
	state := PayableState{Payable: payable, Paid: paid}
	for _, entry := range entries {
		switch entry.Kind {
		case EntryVoid:
			state.Voided = true
		case EntryDebt:
			state.Owed = true
		case EntryVoidRevoke:
			state.Voided = false
		case EntryDebtRevoke:
			state.Owed = false
		default:
			continue
		}
		state.Cause, state.Reason, state.WithdrawnAt = "", "", nil
		if state.Withdrawn() {
			at := entry.CreatedAt
			state.Cause, state.Reason, state.WithdrawnAt = entry.Cause, entry.Reason, &at
		}
	}
	return state
}

// Withdrawn 表示这条应结已作废或已记为欠款，不能重复扣减。
func (s PayableState) Withdrawn() bool { return s.Voided || s.Owed }

// Status 是展示用的状态。付款被冲正后，已记欠款的应结重新变为未付：付款时会与欠款相抵，余额仍然正确。
func (s PayableState) Status() string {
	switch {
	case s.Voided:
		return PayableStatusVoided
	case s.Paid && s.Owed:
		return PayableStatusOwed
	case s.Paid:
		return PayableStatusPaid
	default:
		return PayableStatusUnpaid
	}
}

// Balance 是由流水算出的供应商余额。
type Balance struct {
	SupplierID uint
	Payable    money.Amount
	Debt       money.Amount
	Paid       money.Amount
}

// Offset 计算本次付款应抵扣的欠款：不超过应结合计。欠款为负表示平台曾多扣，负的抵扣会把差额补付给供应商。
func (b Balance) Offset(gross decimal.Decimal) decimal.Decimal {
	return decimal.Min(b.Debt.Decimal, gross)
}

// ValidPaymentMethod 判断付款方式是否可选。
func ValidPaymentMethod(method string) bool { return slices.Contains(PaymentMethods(), method) }
