package gormstore

import (
	"time"

	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
	"github.com/dujiao-next/internal/shared/money"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

func (s *Store) CreateViolation(row *supplydomain.Violation) (bool, error) {
	return insertIgnoringConflict(s.db, row)
}

func (s *Store) ViolationsByItemIDs(itemIDs []uint) ([]supplydomain.Violation, error) {
	if len(itemIDs) == 0 {
		return nil, nil
	}
	var rows []supplydomain.Violation
	err := s.db.Where("active_item_id IN ?", itemIDs).Find(&rows).Error
	return rows, err
}

func (s *Store) ViolationHistory(itemID uint) ([]supplydomain.Violation, error) {
	var rows []supplydomain.Violation
	err := s.db.Where("item_id = ?", itemID).Order("id DESC").Find(&rows).Error
	return rows, err
}

func (s *Store) RevokeViolation(itemID, adminID uint, reason string, at time.Time) (bool, error) {
	result := s.db.Model(&supplydomain.Violation{}).Where("active_item_id = ?", itemID).
		Updates(map[string]any{"active_item_id": nil, "revoked_by": adminID, "revoke_reason": reason, "revoked_at": at.UTC()})
	return result.RowsAffected == 1, result.Error
}

// BannedIdentities 直接由成品号保存的哈希与有效违规推导：清除凭据后哈希仍在，撤销违规后立即解除。
func (s *Store) BannedIdentities(hashes []string) ([]string, error) {
	var banned []string
	for start := 0; start < len(hashes); start += claimLookupChunk {
		chunk := hashes[start:min(start+claimLookupChunk, len(hashes))]
		for _, column := range []string{"login_account_hash", "primary_email_hash"} {
			var found []string
			if err := s.db.Model(&supplydomain.Item{}).
				Where(column+" IN ?", chunk).
				Where("EXISTS (SELECT 1 FROM account_violations v WHERE v.active_item_id = account_items.id)").
				Distinct().Pluck(column, &found).Error; err != nil {
				return nil, err
			}
			banned = append(banned, found...)
		}
	}
	return banned, nil
}

func (s *Store) ItemsByIDs(ids []uint) ([]supplydomain.Item, error) {
	return findByIDs[supplydomain.Item](s.db.Omit("credential_cipher"), ids)
}

func (s *Store) ItemsInScope(scope supplycontract.DelistScope) ([]supplydomain.Item, error) {
	query, err := scoped(s.db.Omit("credential_cipher"), scope)
	if err != nil {
		return nil, err
	}
	var rows []supplydomain.Item
	err = query.Order("id ASC").Find(&rows).Error
	return rows, err
}

// accruable 选出可以生成应结的交付：满质保期、非自营、没有违规、没有处理中的质保内售后，
// 且没有被换掉，也没有在质保内退款。客情退款不影响供应商货款。
func (s *Store) accruable(deliveredBefore time.Time) *gorm.DB {
	return s.db.Model(&supplydomain.Delivery{}).
		Where("account_deliveries.delivered_at <= ?", deliveredBefore.UTC()).
		Where("(account_deliveries.status = ? OR (account_deliveries.status = ? AND account_deliveries.refund_kind = ?))",
			supplydomain.DeliveryStatusActive, supplydomain.DeliveryStatusRefunded, supplydomain.RefundKindGoodwill).
		Where("NOT EXISTS (SELECT 1 FROM supply_payables p WHERE p.delivery_id = account_deliveries.id)").
		Where("NOT EXISTS (SELECT 1 FROM account_violations v WHERE v.active_item_id = account_deliveries.item_id)").
		Where("NOT EXISTS (SELECT 1 FROM account_after_sales a WHERE a.open_delivery_id = account_deliveries.id AND a.in_warranty = ?)", true).
		Where("NOT EXISTS (SELECT 1 FROM suppliers s WHERE s.id = account_deliveries.supplier_id AND s.builtin_key = ?)", supplydomain.SupplierBuiltinSelf)
}

func (s *Store) SuppliersWithAccruals(deliveredBefore time.Time) ([]uint, error) {
	var ids []uint
	err := s.accruable(deliveredBefore).Distinct().Order("supplier_id ASC").Pluck("supplier_id", &ids).Error
	return ids, err
}

func (s *Store) AccruableDeliveries(supplierID uint, deliveredBefore time.Time, limit int) ([]supplydomain.Delivery, error) {
	var rows []supplydomain.Delivery
	err := s.accruable(deliveredBefore).Where("account_deliveries.supplier_id = ?", supplierID).
		Order("account_deliveries.id ASC").Limit(limit).Find(&rows).Error
	return rows, err
}

func (s *Store) CreatePayable(row *supplydomain.Payable) error { return s.db.Create(row).Error }

func (s *Store) PayableByDeliveryID(deliveryID uint) (*supplydomain.Payable, error) {
	return first[supplydomain.Payable](s.db.Where("delivery_id = ?", deliveryID))
}

func (s *Store) PayablesByIDs(ids []uint) ([]supplydomain.Payable, error) {
	return findByIDs[supplydomain.Payable](s.db, ids)
}

// 应结状态在 SQL 里的写法，与 domain.DerivePayable、PayableState.Status 保持一致。
const (
	payablePaid = "EXISTS (SELECT 1 FROM supply_payment_items i JOIN supply_payments p ON p.id = i.payment_id " +
		"WHERE i.payable_id = supply_payables.id AND NOT EXISTS (SELECT 1 FROM supply_payments r WHERE r.reverses_id = p.id))"
	payableVoided = "(SELECT COALESCE(SUM(CASE WHEN e.kind = 'void' THEN 1 WHEN e.kind = 'void_revoke' THEN -1 ELSE 0 END), 0) " +
		"FROM supply_ledger_entries e WHERE e.payable_id = supply_payables.id) > 0"
	payableOwed = "(SELECT COALESCE(SUM(CASE WHEN e.kind = 'debt' THEN 1 WHEN e.kind = 'debt_revoke' THEN -1 ELSE 0 END), 0) " +
		"FROM supply_ledger_entries e WHERE e.payable_id = supply_payables.id) > 0"
)

func (s *Store) ListPayables(filter supplycontract.PayableFilter) ([]supplydomain.Payable, int64, error) {
	query := s.db.Model(&supplydomain.Payable{})
	if filter.SupplierID > 0 {
		query = query.Where("supplier_id = ?", filter.SupplierID)
	}
	switch filter.Status {
	case supplydomain.PayableStatusVoided:
		query = query.Where(payableVoided)
	case supplydomain.PayableStatusOwed:
		query = query.Where(payablePaid + " AND " + payableOwed)
	case supplydomain.PayableStatusPaid:
		query = query.Where(payablePaid + " AND NOT " + payableOwed)
	case supplydomain.PayableStatusUnpaid:
		query = query.Where("NOT " + payablePaid + " AND NOT " + payableVoided)
	}
	return findPage[supplydomain.Payable](query, filter.Page, filter.PageSize)
}

func (s *Store) PaidPayableIDs(ids []uint) ([]uint, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var paid []uint
	err := s.db.Model(&supplydomain.Payable{}).Where("id IN ?", ids).Where(payablePaid).Pluck("id", &paid).Error
	return paid, err
}

func (s *Store) AppendEntries(rows []supplydomain.LedgerEntry) error {
	if len(rows) == 0 {
		return nil
	}
	return s.db.Create(&rows).Error
}

func (s *Store) EntriesByPayableIDs(ids []uint) ([]supplydomain.LedgerEntry, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var rows []supplydomain.LedgerEntry
	err := s.db.Where("payable_id IN ?", ids).Order("id ASC").Find(&rows).Error
	return rows, err
}

// Balances 在 SQL 里按分汇总成整数：SQLite 把小数列存成浮点，直接 SUM 会引入误差。
func (s *Store) Balances(supplierIDs []uint) ([]supplydomain.Balance, error) {
	if len(supplierIDs) == 0 {
		return nil, nil
	}
	var rows []struct {
		SupplierID   uint
		PayableCents int64
		DebtCents    int64
		PaidCents    int64
	}
	err := s.db.Model(&supplydomain.LedgerEntry{}).
		Select("supplier_id, SUM(CAST(ROUND(payable_delta * 100) AS BIGINT)) AS payable_cents, "+
			"SUM(CAST(ROUND(debt_delta * 100) AS BIGINT)) AS debt_cents, "+
			"SUM(CASE WHEN kind IN ? THEN -CAST(ROUND(payable_delta * 100) AS BIGINT) ELSE 0 END) AS paid_cents",
			[]string{supplydomain.EntryPayment, supplydomain.EntryPaymentReversal}).
		Where("supplier_id IN ?", supplierIDs).Group("supplier_id").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	balances := make([]supplydomain.Balance, 0, len(rows))
	for _, row := range rows {
		balances = append(balances, supplydomain.Balance{
			SupplierID: row.SupplierID, Payable: fromCents(row.PayableCents), Debt: fromCents(row.DebtCents), Paid: fromCents(row.PaidCents),
		})
	}
	return balances, nil
}

func fromCents(cents int64) money.Amount { return money.FromDecimal(decimal.New(cents, -2)) }

func (s *Store) CreatePayment(row *supplydomain.Payment) error { return s.db.Create(row).Error }

func (s *Store) CreatePaymentItems(rows []supplydomain.PaymentItem) error {
	if len(rows) == 0 {
		return nil
	}
	return s.db.Create(&rows).Error
}

func (s *Store) PaymentByID(id uint) (*supplydomain.Payment, error) {
	return first[supplydomain.Payment](s.db.Where("id = ?", id))
}

func (s *Store) ReversalOf(paymentID uint) (*supplydomain.Payment, error) {
	return first[supplydomain.Payment](s.db.Where("reverses_id = ?", paymentID))
}

func (s *Store) ReversedPaymentIDs(ids []uint) ([]uint, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var reversed []uint
	err := s.db.Model(&supplydomain.Payment{}).Where("reverses_id IN ?", ids).Pluck("reverses_id", &reversed).Error
	return reversed, err
}

func (s *Store) ListPayments(filter supplycontract.LedgerFilter) ([]supplydomain.Payment, int64, error) {
	query := s.db.Model(&supplydomain.Payment{})
	if filter.SupplierID > 0 {
		query = query.Where("supplier_id = ?", filter.SupplierID)
	}
	return findPage[supplydomain.Payment](query, filter.Page, filter.PageSize)
}

func (s *Store) PaymentItemsByPaymentIDs(ids []uint) ([]supplydomain.PaymentItem, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var rows []supplydomain.PaymentItem
	err := s.db.Where("payment_id IN ?", ids).Order("id ASC").Find(&rows).Error
	return rows, err
}
