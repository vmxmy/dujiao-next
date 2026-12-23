package gormstore

import (
	"strings"
	"time"

	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"

	"gorm.io/gorm"
)

func (s *Store) ListAccountTypes() ([]supplydomain.AccountType, error) {
	var rows []supplydomain.AccountType
	if err := s.db.Order("code ASC, version DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

func (s *Store) LatestAccountType(code string) (*supplydomain.AccountType, error) {
	return first[supplydomain.AccountType](s.db.Where("code = ?", code).Order("version DESC"))
}

func (s *Store) AccountTypesByIDs(ids []uint) ([]supplydomain.AccountType, error) {
	return findByIDs[supplydomain.AccountType](s.db, ids)
}

func (s *Store) SelfSupplier() (*supplydomain.Supplier, error) {
	return first[supplydomain.Supplier](s.db.Where("builtin_key = ?", supplydomain.SupplierBuiltinSelf))
}

func (s *Store) SupplierByID(id uint) (*supplydomain.Supplier, error) {
	return first[supplydomain.Supplier](s.db.Where("id = ?", id))
}

func (s *Store) SupplierByUserID(userID uint) (*supplydomain.Supplier, error) {
	return first[supplydomain.Supplier](s.db.Where("user_id = ?", userID))
}

func (s *Store) SuppliersByIDs(ids []uint) ([]supplydomain.Supplier, error) {
	return findByIDs[supplydomain.Supplier](s.db, ids)
}

func (s *Store) ListSuppliers(filter supplycontract.SupplierFilter) ([]supplydomain.Supplier, int64, error) {
	query := s.db.Model(&supplydomain.Supplier{})
	if filter.Status != "" {
		query = query.Where("status = ?", filter.Status)
	}
	if keyword := strings.TrimSpace(filter.Keyword); keyword != "" {
		query = query.Where("LOWER(name) LIKE ?", "%"+strings.ToLower(keyword)+"%")
	}
	return findPage[supplydomain.Supplier](query, filter.Page, filter.PageSize)
}

func (s *Store) CreateSupplier(supplier *supplydomain.Supplier) error {
	inserted, err := insertIgnoringConflict(s.db, supplier)
	if err != nil {
		return err
	}
	if !inserted {
		return supplycontract.ErrSupplierExists
	}
	return nil
}

func (s *Store) UpdateSupplierProfile(id uint, name, note string) error {
	return s.db.Model(&supplydomain.Supplier{}).Where("id = ?", id).
		Updates(map[string]any{"name": name, "note": note}).Error
}

func (s *Store) SetSupplierStatus(id uint, status string, disabledAt *time.Time) error {
	return s.db.Model(&supplydomain.Supplier{}).Where("id = ?", id).
		Updates(map[string]any{"status": status, "disabled_at": disabledAt}).Error
}

// LockActiveSupplier 用一次条件更新占住供应商行：两种数据库都会让并发的停用操作等到本事务结束。
func (s *Store) LockActiveSupplier(id uint) (bool, error) {
	result := s.db.Model(&supplydomain.Supplier{}).
		Where("id = ? AND status = ?", id, supplydomain.SupplierStatusActive).
		Update("status", supplydomain.SupplierStatusActive)
	return result.RowsAffected == 1, result.Error
}

func (s *Store) LockSupplier(id uint) error {
	return s.db.Model(&supplydomain.Supplier{}).Where("id = ?", id).
		Update("status", gorm.Expr("status")).Error
}

func (s *Store) SpecByID(id uint) (*supplydomain.Spec, error) {
	return first[supplydomain.Spec](s.db.Where("id = ?", id))
}

func (s *Store) ListSpecs(enabledOnly bool) ([]supplydomain.Spec, error) {
	query := s.db.Order("id DESC")
	if enabledOnly {
		query = query.Where("enabled = ?", true)
	}
	var rows []supplydomain.Spec
	if err := query.Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

func (s *Store) CreateSpec(spec *supplydomain.Spec) error {
	inserted, err := insertIgnoringConflict(s.db, spec)
	if err != nil {
		return err
	}
	if !inserted {
		return supplycontract.ErrSpecExists
	}
	return nil
}

func (s *Store) UpdateSpec(id uint, accountTypeCode string, enabled bool, delistDays int) error {
	return s.db.Model(&supplydomain.Spec{}).Where("id = ?", id).
		Updates(map[string]any{"account_type_code": accountTypeCode, "enabled": enabled, "delist_days": delistDays}).Error
}

func (s *Store) SpecBySKU(skuID uint) (*supplydomain.Spec, error) {
	return first[supplydomain.Spec](s.db.Where("sku_id = ?", skuID))
}

func (s *Store) CreateAccessLog(log *supplydomain.CredentialAccessLog) error {
	return s.db.Create(log).Error
}

func (s *Store) ListAccessLogs(filter supplycontract.AccessLogFilter) ([]supplydomain.CredentialAccessLog, int64, error) {
	query := s.db.Model(&supplydomain.CredentialAccessLog{})
	if filter.ItemID > 0 {
		query = query.Where("item_id = ?", filter.ItemID)
	}
	return findPage[supplydomain.CredentialAccessLog](query, filter.Page, filter.PageSize)
}
