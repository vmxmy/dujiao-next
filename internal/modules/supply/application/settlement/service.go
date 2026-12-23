package settlement

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
	"github.com/dujiao-next/internal/shared/money"

	"github.com/shopspring/decimal"
)

const (
	accrualBatch = 100
	// MaxPayablesPerPayment 限制一次付款登记可选的应结数量。
	MaxPayablesPerPayment = 500
	maxReferenceLength    = 128
)

// ItemDirectory 提供成品号的打码摘要。
type ItemDirectory interface {
	ItemSummaries(itemIDs []uint) (map[uint]supplycontract.ItemSummary, error)
}

// Service 管理供应商应结、付款登记与冲正。所有写入都先占住供应商行，同一供应商的账务因此逐个执行。
type Service struct {
	store supplycontract.Store
	items ItemDirectory
	clock func() time.Time
}

func NewService(store supplycontract.Store, items ItemDirectory, now func() time.Time) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{store: store, items: items, clock: now}
}

func (s *Service) now() time.Time { return s.clock().UTC() }

// Accrue 为满质保期的交付生成应结，由 worker 周期调用，可以重复执行。返回新生成的数量。
func (s *Service) Accrue() (int, error) {
	cutoff := s.now().Add(-supplydomain.WarrantyPeriod)
	supplierIDs, err := s.store.SuppliersWithAccruals(cutoff)
	if err != nil {
		return 0, fmt.Errorf("list suppliers with accruals: %w", err)
	}
	total := 0
	var failures []error
	for _, supplierID := range supplierIDs {
		created, err := s.accrueSupplier(supplierID, cutoff)
		total += created
		if err != nil {
			failures = append(failures, fmt.Errorf("accrue supplier %d: %w", supplierID, err))
		}
	}
	return total, errors.Join(failures...)
}

func (s *Service) accrueSupplier(supplierID uint, cutoff time.Time) (int, error) {
	total := 0
	for {
		created := 0
		err := s.store.WithinTransaction(func(tx supplycontract.Store) error {
			if err := tx.LockSupplier(supplierID); err != nil {
				return err
			}
			deliveries, err := tx.AccruableDeliveries(supplierID, cutoff, accrualBatch)
			if err != nil {
				return err
			}
			itemIDs := make([]uint, 0, len(deliveries))
			for _, delivery := range deliveries {
				itemIDs = append(itemIDs, delivery.ItemID)
			}
			items, err := tx.ItemsByIDs(itemIDs)
			if err != nil {
				return err
			}
			prices := make(map[uint]money.Amount, len(items))
			for _, item := range items {
				prices[item.ID] = item.SupplyPrice
			}
			for _, delivery := range deliveries {
				price, ok := prices[delivery.ItemID]
				if !ok {
					return supplycontract.ErrItemNotFound
				}
				if err := s.createPayable(tx, delivery, price); err != nil {
					return err
				}
			}
			created = len(deliveries)
			return nil
		})
		if err != nil {
			return total, err
		}
		total += created
		if created < accrualBatch {
			return total, nil
		}
	}
}

func (s *Service) createPayable(tx supplycontract.Store, delivery supplydomain.Delivery, price money.Amount) error {
	now := s.now()
	payable := &supplydomain.Payable{
		SupplierID: delivery.SupplierID, DeliveryID: delivery.ID, ItemID: delivery.ItemID, Amount: price, CreatedAt: now,
	}
	if err := tx.CreatePayable(payable); err != nil {
		return err
	}
	return tx.AppendEntries([]supplydomain.LedgerEntry{{
		SupplierID: delivery.SupplierID, Kind: supplydomain.EntryPayable, PayableDelta: price, DebtDelta: zero(),
		PayableID: &payable.ID, CreatedAt: now,
	}})
}

// PayInput 是一次线下付款登记。GrossAmount、OffsetAmount、PaidAmount 必须等于登记时的实际结果，
// 财务看到的金额已经变化时登记失败，不会静默改数。
type PayInput struct {
	SupplierID   uint
	PayableIDs   []uint
	GrossAmount  decimal.Decimal
	OffsetAmount decimal.Decimal
	PaidAmount   decimal.Decimal
	Method       string
	Reference    string
	PaidAt       time.Time
	Note         string
	AdminID      uint
}

// Pay 登记一次线下付款，自动抵扣欠款。不会发起任何真实转账。
func (s *Service) Pay(input PayInput) (*supplydomain.Payment, error) {
	note, err := optionalText(input.Note)
	if err != nil {
		return nil, err
	}
	payment := supplydomain.Payment{
		SupplierID: input.SupplierID, Method: strings.TrimSpace(input.Method), Reference: strings.TrimSpace(input.Reference),
		PaidAt: input.PaidAt.UTC(), Reason: note, AdminID: input.AdminID,
	}
	if input.PaidAmount.IsZero() {
		payment.Method, payment.Reference = supplydomain.PaymentMethodOffset, ""
	} else if !supplydomain.ValidPaymentMethod(payment.Method) {
		return nil, supplycontract.ErrPaymentMethodInvalid
	} else if payment.Reference == "" || utf8.RuneCountInString(payment.Reference) > maxReferenceLength {
		return nil, supplycontract.ErrPaymentReference
	}
	if payment.PaidAt.IsZero() || payment.PaidAt.After(s.now()) {
		return nil, supplycontract.ErrPaymentTimeInvalid
	}
	ids := slices.Clone(input.PayableIDs)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if len(ids) > MaxPayablesPerPayment {
		return nil, supplycontract.ErrPayableNotPayable
	}
	supplier, err := s.store.SupplierByID(input.SupplierID)
	if err != nil {
		return nil, err
	}
	if supplier == nil {
		return nil, supplycontract.ErrSupplierNotFound
	}
	err = s.store.WithinTransaction(func(tx supplycontract.Store) error {
		if err := tx.LockSupplier(input.SupplierID); err != nil {
			return err
		}
		gross, err := unpaidTotal(tx, input.SupplierID, ids)
		if err != nil {
			return err
		}
		balance, err := balanceOf(tx, input.SupplierID)
		if err != nil {
			return err
		}
		// 没有选应结时，只允许补付平台曾多扣的部分。
		if len(ids) == 0 && !balance.Debt.IsNegative() {
			return supplycontract.ErrPayableNotPayable
		}
		offset := balance.Offset(gross)
		paid := gross.Sub(offset)
		if !gross.Equal(input.GrossAmount) || !offset.Equal(input.OffsetAmount) || !paid.Equal(input.PaidAmount) {
			return supplycontract.ErrPaymentAmountMismatch
		}
		payment.GrossAmount, payment.OffsetAmount, payment.PaidAmount = money.FromDecimal(gross), money.FromDecimal(offset), money.FromDecimal(paid)
		payment.CreatedAt = s.now()
		if err := tx.CreatePayment(&payment); err != nil {
			return err
		}
		items := make([]supplydomain.PaymentItem, 0, len(ids))
		for _, id := range ids {
			items = append(items, supplydomain.PaymentItem{PaymentID: payment.ID, PayableID: id})
		}
		if err := tx.CreatePaymentItems(items); err != nil {
			return err
		}
		return tx.AppendEntries(paymentEntries(payment, supplydomain.EntryPayment, supplydomain.EntryOffset))
	})
	if err != nil {
		return nil, err
	}
	return &payment, nil
}

// Reverse 冲正一笔付款登记：付款与抵扣一并撤回，应结重新变为未付。每笔付款只能冲正一次。
func (s *Service) Reverse(paymentID, adminID uint, rawReason string) (*supplydomain.Payment, error) {
	reason, err := optionalText(rawReason)
	if err != nil {
		return nil, err
	}
	if reason == "" {
		return nil, supplycontract.ErrReasonRequired
	}
	original, err := s.store.PaymentByID(paymentID)
	if err != nil {
		return nil, err
	}
	if original == nil || original.ReversesID != nil {
		return nil, supplycontract.ErrPaymentNotFound
	}
	var reversal supplydomain.Payment
	err = s.store.WithinTransaction(func(tx supplycontract.Store) error {
		if err := tx.LockSupplier(original.SupplierID); err != nil {
			return err
		}
		existing, err := tx.ReversalOf(original.ID)
		if err != nil {
			return err
		}
		if existing != nil {
			return supplycontract.ErrPaymentReversed
		}
		now := s.now()
		reversal = supplydomain.Payment{
			SupplierID: original.SupplierID, ReversesID: &original.ID, GrossAmount: negate(original.GrossAmount),
			OffsetAmount: negate(original.OffsetAmount), PaidAmount: negate(original.PaidAmount),
			Method: original.Method, Reference: original.Reference, PaidAt: now, Reason: reason, AdminID: adminID, CreatedAt: now,
		}
		if err := tx.CreatePayment(&reversal); err != nil {
			return err
		}
		return tx.AppendEntries(paymentEntries(reversal, supplydomain.EntryPaymentReversal, supplydomain.EntryOffsetReversal))
	})
	if err != nil {
		return nil, err
	}
	return &reversal, nil
}

// paymentEntries 把一笔付款或冲正写成流水：实付只减少应结，抵扣同时减少应结与欠款。
func paymentEntries(payment supplydomain.Payment, paidKind, offsetKind string) []supplydomain.LedgerEntry {
	base := supplydomain.LedgerEntry{
		SupplierID: payment.SupplierID, PaymentID: &payment.ID, Reason: payment.Reason, AdminID: &payment.AdminID, CreatedAt: payment.CreatedAt,
	}
	var entries []supplydomain.LedgerEntry
	if !payment.PaidAmount.IsZero() {
		entry := base
		entry.Kind, entry.PayableDelta, entry.DebtDelta = paidKind, negate(payment.PaidAmount), zero()
		entries = append(entries, entry)
	}
	if !payment.OffsetAmount.IsZero() {
		entry := base
		entry.Kind, entry.PayableDelta, entry.DebtDelta = offsetKind, negate(payment.OffsetAmount), negate(payment.OffsetAmount)
		entries = append(entries, entry)
	}
	return entries
}

func unpaidTotal(tx supplycontract.Store, supplierID uint, ids []uint) (decimal.Decimal, error) {
	payables, err := tx.PayablesByIDs(ids)
	if err != nil {
		return decimal.Zero, err
	}
	if len(payables) != len(ids) {
		return decimal.Zero, supplycontract.ErrPayableNotPayable
	}
	states, err := deriveStates(tx, payables)
	if err != nil {
		return decimal.Zero, err
	}
	total := decimal.Zero
	for _, state := range states {
		if state.SupplierID != supplierID || state.Status() != supplydomain.PayableStatusUnpaid {
			return decimal.Zero, supplycontract.ErrPayableNotPayable
		}
		total = total.Add(state.Amount.Decimal)
	}
	return total, nil
}

func balanceOf(store supplycontract.SettlementStore, supplierID uint) (supplydomain.Balance, error) {
	balances, err := store.Balances([]uint{supplierID})
	if err != nil {
		return supplydomain.Balance{}, err
	}
	if len(balances) == 0 {
		return supplydomain.Balance{SupplierID: supplierID, Payable: zero(), Debt: zero(), Paid: zero()}, nil
	}
	return balances[0], nil
}

func optionalText(raw string) (string, error) {
	text := strings.TrimSpace(raw)
	if utf8.RuneCountInString(text) > supplydomain.MaxReasonLength {
		return "", supplycontract.ErrReasonTooLong
	}
	return text, nil
}
