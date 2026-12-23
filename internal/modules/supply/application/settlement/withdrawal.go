package settlement

import (
	"fmt"
	"slices"
	"time"

	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
	"github.com/dujiao-next/internal/shared/money"

	"github.com/shopspring/decimal"
)

// Change 说明是谁因为什么改变了应结是否应付。
type Change struct {
	Reason  string
	AdminID uint
	At      time.Time
}

// Sync 让一次交付的应结与当前事实一致：有效违规、处理中的质保售后、已成立的换号或质保退款都要收回，
// 理由全部消失才恢复。收回时未付的作废、已付的记为欠款；恢复时追加相反的流水，不改写旧流水。
// 返回本次收回写入的流水类型，没有收回时为空串。调用方必须已占住供应商行。
func Sync(tx supplycontract.Store, deliveryID uint, change Change) (string, error) {
	state, err := stateOf(tx, deliveryID)
	if err != nil || state == nil {
		return "", err
	}
	causes, err := withholdingCauses(tx, deliveryID, change)
	if err != nil {
		return "", err
	}
	if state.Withdrawn() && slices.ContainsFunc(causes, func(c cause) bool { return c.kind == state.Cause }) {
		return "", nil
	}
	var entries []supplydomain.LedgerEntry
	if state.Withdrawn() {
		entries = append(entries, restoreEntry(*state, change))
	}
	withdrawn := ""
	if len(causes) > 0 {
		entry := withdrawEntry(*state, causes[0], change)
		entries = append(entries, entry)
		withdrawn = entry.Kind
	}
	return withdrawn, tx.AppendEntries(entries)
}

// cause 是一个不应付款的理由；reason 写入流水。
type cause struct {
	kind   string
	reason string
}

// withholdingCauses 列出当前不应付款的理由，违规在前。
func withholdingCauses(tx supplycontract.Store, deliveryID uint, change Change) ([]cause, error) {
	delivery, err := tx.DeliveryByID(deliveryID)
	if err != nil {
		return nil, err
	}
	if delivery == nil {
		return nil, supplycontract.ErrDeliveryNotFound
	}
	var causes []cause
	violations, err := tx.ViolationsByItemIDs([]uint{delivery.ItemID})
	if err != nil {
		return nil, err
	}
	if len(violations) > 0 {
		causes = append(causes, cause{supplydomain.CauseViolation, violations[0].Reason})
	}
	open, err := tx.OpenAfterSalesByDeliveryIDs([]uint{deliveryID})
	if err != nil {
		return nil, err
	}
	underWarranty := slices.ContainsFunc(open, func(afterSale supplydomain.AfterSale) bool { return afterSale.InWarranty })
	if underWarranty || delivery.FailedWarranty() {
		causes = append(causes, cause{supplydomain.CauseAfterSale, change.Reason})
	}
	return causes, nil
}

func withdrawEntry(state supplydomain.PayableState, why cause, change Change) supplydomain.LedgerEntry {
	entry := entryFor(state, why, change)
	if state.Paid {
		entry.Kind, entry.DebtDelta = supplydomain.EntryDebt, state.Amount
	} else {
		entry.Kind, entry.PayableDelta = supplydomain.EntryVoid, negate(state.Amount)
	}
	return entry
}

func restoreEntry(state supplydomain.PayableState, change Change) supplydomain.LedgerEntry {
	entry := entryFor(state, cause{state.Cause, change.Reason}, change)
	if state.Owed {
		entry.Kind, entry.DebtDelta = supplydomain.EntryDebtRevoke, negate(state.Amount)
	} else {
		entry.Kind, entry.PayableDelta = supplydomain.EntryVoidRevoke, state.Amount
	}
	return entry
}

func entryFor(state supplydomain.PayableState, why cause, change Change) supplydomain.LedgerEntry {
	payableID := state.ID
	return supplydomain.LedgerEntry{
		SupplierID: state.SupplierID, PayableID: &payableID, PayableDelta: zero(), DebtDelta: zero(),
		Cause: why.kind, Reason: why.reason, AdminID: &change.AdminID, CreatedAt: change.At.UTC(),
	}
}

func stateOf(store supplycontract.SettlementStore, deliveryID uint) (*supplydomain.PayableState, error) {
	payable, err := store.PayableByDeliveryID(deliveryID)
	if err != nil || payable == nil {
		return nil, err
	}
	states, err := deriveStates(store, []supplydomain.Payable{*payable})
	if err != nil {
		return nil, err
	}
	return &states[0], nil
}

// deriveStates 由流水推导一组应结的状态，顺序与 payables 一致。
func deriveStates(store supplycontract.SettlementStore, payables []supplydomain.Payable) ([]supplydomain.PayableState, error) {
	ids := make([]uint, 0, len(payables))
	for _, payable := range payables {
		ids = append(ids, payable.ID)
	}
	entries, err := store.EntriesByPayableIDs(ids)
	if err != nil {
		return nil, fmt.Errorf("load payable entries: %w", err)
	}
	paidIDs, err := store.PaidPayableIDs(ids)
	if err != nil {
		return nil, fmt.Errorf("load paid payables: %w", err)
	}
	byPayable := make(map[uint][]supplydomain.LedgerEntry, len(payables))
	for _, entry := range entries {
		byPayable[*entry.PayableID] = append(byPayable[*entry.PayableID], entry)
	}
	paid := make(map[uint]bool, len(paidIDs))
	for _, id := range paidIDs {
		paid[id] = true
	}
	states := make([]supplydomain.PayableState, 0, len(payables))
	for _, payable := range payables {
		states = append(states, supplydomain.DerivePayable(payable, byPayable[payable.ID], paid[payable.ID]))
	}
	return states, nil
}

func negate(amount money.Amount) money.Amount { return money.FromDecimal(amount.Neg()) }

func zero() money.Amount { return money.FromDecimal(decimal.Zero) }
