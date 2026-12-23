package settlement

import (
	"fmt"
	"time"

	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
	"github.com/dujiao-next/internal/shared/money"

	"github.com/shopspring/decimal"
)

// Withdrawal 说明为什么收回一条应结。
type Withdrawal struct {
	Cause   string
	Reason  string
	AdminID uint
	At      time.Time
}

// Withdraw 收回一次交付已生成的应结：未付则作废，已付则记为欠款。返回写入的流水类型；
// 没有应结或已经收回过时返回空串。调用方必须已占住供应商行。
func Withdraw(tx supplycontract.SettlementStore, deliveryID uint, withdrawal Withdrawal) (string, error) {
	state, err := stateOf(tx, deliveryID)
	if err != nil || state == nil || state.Withdrawn() {
		return "", err
	}
	entry := entryFor(*state, withdrawal)
	if state.Paid {
		entry.Kind = supplydomain.EntryDebt
		entry.DebtDelta = state.Amount
	} else {
		entry.Kind = supplydomain.EntryVoid
		entry.PayableDelta = negate(state.Amount)
	}
	return entry.Kind, tx.AppendEntries([]supplydomain.LedgerEntry{entry})
}

// Restore 在售后不成立时恢复因这次售后收回的应结；因违规收回的，或该号已查实违规的，不恢复。
// 调用方必须已占住供应商行。
func Restore(tx supplycontract.SettlementStore, delivery supplydomain.Delivery, withdrawal Withdrawal) error {
	state, err := stateOf(tx, delivery.ID)
	if err != nil || state == nil || !state.Withdrawn() || state.Cause != withdrawal.Cause {
		return err
	}
	violations, err := tx.ViolationsByItemIDs([]uint{delivery.ItemID})
	if err != nil || len(violations) > 0 {
		return err
	}
	entry := entryFor(*state, withdrawal)
	if state.Owed {
		entry.Kind = supplydomain.EntryDebtRevoke
		entry.DebtDelta = negate(state.Amount)
	} else {
		entry.Kind = supplydomain.EntryVoidRevoke
		entry.PayableDelta = state.Amount
	}
	return tx.AppendEntries([]supplydomain.LedgerEntry{entry})
}

func entryFor(state supplydomain.PayableState, withdrawal Withdrawal) supplydomain.LedgerEntry {
	payableID := state.ID
	return supplydomain.LedgerEntry{
		SupplierID: state.SupplierID, PayableID: &payableID, Cause: withdrawal.Cause, Reason: withdrawal.Reason,
		AdminID: &withdrawal.AdminID, CreatedAt: withdrawal.At.UTC(),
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
