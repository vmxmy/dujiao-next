package gormstore

import (
	"errors"

	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Store 持久化供应商、供货规格、批次、成品号与付款凭证。
type Store struct {
	db *gorm.DB
}

var _ supplycontract.Store = (*Store)(nil)

func New(db *gorm.DB) *Store {
	return &Store{db: db}
}

// WithinTransaction 把闭包收到的 Store 绑定到同一事务。
func (s *Store) WithinTransaction(fn func(tx supplycontract.Store) error) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		return fn(New(tx))
	})
}

// Migrate 建表并写入内置字段模板与自营供应商；重复执行或多进程同时启动都不会产生重复数据。
func Migrate(db *gorm.DB) error {
	if err := db.AutoMigrate(
		&supplydomain.AccountType{},
		&supplydomain.Supplier{},
		&supplydomain.Spec{},
		&supplydomain.Batch{},
		&supplydomain.Item{},
		&supplydomain.Claim{},
		&supplydomain.PaymentProof{},
		&supplydomain.CredentialAccessLog{},
		&supplydomain.Delivery{},
		&supplydomain.DeliveryHold{},
		&supplydomain.AfterSale{},
		&supplydomain.Screenshot{},
		&supplydomain.Violation{},
		&supplydomain.Payable{},
		&supplydomain.LedgerEntry{},
		&supplydomain.Payment{},
		&supplydomain.PaymentItem{},
	); err != nil {
		return err
	}
	if err := backfillListing(db); err != nil {
		return err
	}
	if err := backfillDeliveries(db); err != nil {
		return err
	}
	for _, accountType := range supplydomain.BuiltinAccountTypes() {
		if _, err := insertIgnoringConflict(db, &accountType); err != nil {
			return err
		}
	}
	builtinKey := supplydomain.SupplierBuiltinSelf
	_, err := insertIgnoringConflict(db, &supplydomain.Supplier{
		BuiltinKey: &builtinKey,
		Name:       supplydomain.SelfSupplierName,
		Status:     supplydomain.SupplierStatusActive,
	})
	return err
}

// insertIgnoringConflict 返回是否真正写入；唯一约束冲突不会中断 PostgreSQL 事务。
func insertIgnoringConflict(db *gorm.DB, row any) (bool, error) {
	result := db.Clauses(clause.OnConflict{DoNothing: true}).Create(row)
	return result.RowsAffected > 0, result.Error
}

func first[T any](query *gorm.DB) (*T, error) {
	var row T
	if err := query.First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}

func findPage[T any](query *gorm.DB, page, pageSize int) ([]T, int64, error) {
	var total int64
	if err := query.Model(new(T)).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []T
	if err := query.Order("id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

func findByIDs[T any](db *gorm.DB, ids []uint) ([]T, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var rows []T
	if err := db.Where("id IN ?", ids).Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}
