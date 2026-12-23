package gormstore

import (
	"errors"
	"slices"
	"time"

	cardsecretcontract "github.com/dujiao-next/internal/modules/cardsecret/contract"
	cardsecretdomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
	cardsecretgormstore "github.com/dujiao-next/internal/modules/cardsecret/infrastructure/gormstore"
	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// writeChunk 避免一次写入带入过多绑定参数。
const writeChunk = 500

func (s *Store) CardSecrets() cardsecretcontract.AccountStock {
	return cardsecretgormstore.New(s.db)
}

// GuardPlainStock 供卡密库存在写入普通卡密前调用：先占住 SKU 行，再拒绝成品号独占的 SKU。
func GuardPlainStock(tx *gorm.DB, skuIDs []uint) error {
	store := New(tx)
	if _, err := store.lockSKUs(skuIDs); err != nil {
		return err
	}
	exclusive, err := store.supplySKUs(skuIDs)
	if err != nil {
		return err
	}
	if len(exclusive) > 0 {
		return cardsecretcontract.ErrAccountSKU
	}
	return nil
}

func (s *Store) LockSKU(skuID uint) (bool, error) {
	locked, err := s.lockSKUs([]uint{skuID})
	return len(locked) == 1, err
}

func (s *Store) lockSKUs(skuIDs []uint) ([]uint, error) {
	var locked []uint
	err := s.db.Model(&productdomain.ProductSKU{}).Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id IN ? AND deleted_at IS NULL", skuIDs).Order("id ASC").Pluck("id", &locked).Error
	return locked, err
}

func (s *Store) IsSupplySKU(skuID uint) (bool, error) {
	ids, err := s.supplySKUs([]uint{skuID})
	return len(ids) > 0, err
}

func (s *Store) AccountSKUIDs(skuIDs []uint) ([]uint, error) {
	if len(skuIDs) == 0 {
		return nil, nil
	}
	return s.withoutPlainStock(s.supplySKUs(skuIDs))
}

func (s *Store) ListAccountSKUIDs() ([]uint, error) {
	return s.withoutPlainStock(s.supplySKUs(nil))
}

func (s *Store) withoutPlainStock(skuIDs []uint, err error) ([]uint, error) {
	if err != nil || len(skuIDs) == 0 {
		return nil, err
	}
	var plain []uint
	if err := s.db.Model(&cardsecretdomain.Secret{}).
		Where("sku_id IN ? AND kind = ? AND status IN ? AND deleted_at IS NULL", skuIDs, cardsecretdomain.KindCard,
			[]string{cardsecretdomain.StatusAvailable, cardsecretdomain.StatusReserved}).
		Distinct().Pluck("sku_id", &plain).Error; err != nil {
		return nil, err
	}
	return slices.DeleteFunc(skuIDs, func(id uint) bool { return slices.Contains(plain, id) }), nil
}

// supplySKUs 返回由供货独占的 SKU；skuIDs 为空表示不限范围。
func (s *Store) supplySKUs(skuIDs []uint) ([]uint, error) {
	scope := func(query *gorm.DB) *gorm.DB {
		if len(skuIDs) == 0 {
			return query
		}
		return query.Where("sku_id IN ?", skuIDs)
	}
	var accepting, holding []uint
	if err := scope(s.db.Model(&supplydomain.Spec{})).
		Where("enabled = ?", true).Pluck("sku_id", &accepting).Error; err != nil {
		return nil, err
	}
	if err := scope(s.db.Model(&supplydomain.Item{})).
		Where("status IN ? AND NOT "+cardExists("cs.status = ?"), supplydomain.UnsoldItemStatuses(), cardsecretdomain.StatusUsed).
		Distinct().Pluck("sku_id", &holding).Error; err != nil {
		return nil, err
	}
	seen := make(map[uint]struct{}, len(accepting)+len(holding))
	result := make([]uint, 0, len(accepting)+len(holding))
	for _, id := range append(accepting, holding...) {
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			result = append(result, id)
		}
	}
	return result, nil
}

// cardExists 生成「成品号关联的卡密行满足条件」的子查询。
func cardExists(condition string) string {
	return "EXISTS (SELECT 1 FROM card_secrets cs WHERE cs.id = account_items.card_secret_id AND " + condition + ")"
}

func whereSaleStatus(query *gorm.DB, status string) *gorm.DB {
	query = query.Where("account_items.status = ?", supplydomain.ItemStatusApproved)
	const live = "cs.deleted_at IS NULL AND cs.withdraw_requested_at IS NULL AND (cs.sale_ends_at IS NULL OR cs.sale_ends_at > ?)"
	now := time.Now().UTC()
	switch status {
	case supplydomain.SaleStatusUnlisted:
		return query.Where("card_secret_id IS NULL")
	case supplydomain.SaleStatusOnSale:
		return query.Where(cardExists("cs.status = ? AND "+live), cardsecretdomain.StatusAvailable, now)
	case supplydomain.SaleStatusReserved:
		return query.Where(cardExists("cs.status = ? AND "+live), cardsecretdomain.StatusReserved, now)
	case supplydomain.SaleStatusSold:
		return query.Where(cardExists("cs.status = ?"), cardsecretdomain.StatusUsed)
	default:
		return query.Where("card_secret_id IS NOT NULL AND NOT "+cardExists("(cs.status = ? OR ("+live+"))"), cardsecretdomain.StatusUsed, now)
	}
}

func (s *Store) UnsoldItems(scope supplycontract.DelistScope) ([]supplydomain.Item, error) {
	query, err := scoped(s.db.Omit("credential_cipher"), scope)
	if err != nil {
		return nil, err
	}
	var rows []supplydomain.Item
	err = query.Where("status IN ? AND NOT "+cardExists("cs.status = ?"), supplydomain.UnsoldItemStatuses(), cardsecretdomain.StatusUsed).
		Order("id ASC").Find(&rows).Error
	return rows, err
}

// scoped 拒绝没有范围的批量操作，防止误下架全部库存。
func scoped(query *gorm.DB, scope supplycontract.DelistScope) (*gorm.DB, error) {
	switch scope {
	case supplycontract.DelistScope{SupplierID: scope.SupplierID}:
		if scope.SupplierID > 0 {
			return query.Where("supplier_id = ?", scope.SupplierID), nil
		}
	case supplycontract.DelistScope{BatchID: scope.BatchID}:
		return query.Where("batch_id = ?", scope.BatchID), nil
	case supplycontract.DelistScope{ItemID: scope.ItemID}:
		return query.Where("id = ?", scope.ItemID), nil
	}
	return nil, errors.New("supply: delist scope must name exactly one supplier, batch or item")
}

func (s *Store) CloseItems(ids []uint, delisting supplycontract.Delisting) error {
	return inChunks(ids, func(chunk []uint) error {
		if err := s.db.Model(&supplydomain.Item{}).
			Where("id IN ? AND status IN ?", chunk, supplydomain.UnsoldItemStatuses()).
			Updates(map[string]any{
				"status":              supplydomain.ItemStatusDelisted,
				"status_reason":       delisting.Reason,
				"delisted_by":         operator(delisting.AdminID),
				"delisted_at":         delisting.At,
				"closed_at":           delisting.At,
				"delist_requested_at": nil,
				"revision":            gorm.Expr("revision + 1"),
			}).Error; err != nil {
			return err
		}
		return s.db.Where("item_id IN ?", chunk).Delete(&supplydomain.Claim{}).Error
	})
}

func (s *Store) MarkDelisting(ids []uint, delisting supplycontract.Delisting) error {
	return inChunks(ids, func(chunk []uint) error {
		return s.db.Model(&supplydomain.Item{}).
			Where("id IN ? AND status = ?", chunk, supplydomain.ItemStatusApproved).
			Updates(map[string]any{
				"status_reason":       delisting.Reason,
				"delisted_by":         operator(delisting.AdminID),
				"delist_requested_at": nil,
				"revision":            gorm.Expr("revision + 1"),
			}).Error
	})
}

func operator(adminID uint) any {
	if adminID == 0 {
		return nil
	}
	return adminID
}

func inChunks(ids []uint, apply func(chunk []uint) error) error {
	for start := 0; start < len(ids); start += writeChunk {
		if err := apply(ids[start:min(start+writeChunk, len(ids))]); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ListedItemsBySKU(skuID uint) ([]supplydomain.Item, error) {
	var rows []supplydomain.Item
	err := s.db.Omit("credential_cipher").
		Where("sku_id = ? AND status = ? AND card_secret_id IS NOT NULL", skuID, supplydomain.ItemStatusApproved).
		Order("id ASC").Find(&rows).Error
	return rows, err
}

func (s *Store) UnlistedItems(afterID uint, limit int) ([]supplydomain.Item, error) {
	var rows []supplydomain.Item
	err := s.db.Omit("credential_cipher").
		Where("id > ? AND status = ? AND card_secret_id IS NULL", afterID, supplydomain.ItemStatusApproved).
		Order("id ASC").Limit(limit).Find(&rows).Error
	return rows, err
}

func (s *Store) WithdrawnCardSecretIDs(limit int) ([]uint, error) {
	var ids []uint
	err := s.db.Model(&supplydomain.Item{}).
		Where("status = ? AND "+cardExists("cs.deleted_at IS NOT NULL AND cs.status <> ?"), supplydomain.ItemStatusApproved, cardsecretdomain.StatusUsed).
		Order("id ASC").Limit(limit).Pluck("card_secret_id", &ids).Error
	return ids, err
}

func (s *Store) ItemsByCardSecretIDs(cardSecretIDs []uint) ([]supplydomain.Item, error) {
	if len(cardSecretIDs) == 0 {
		return nil, nil
	}
	var rows []supplydomain.Item
	err := s.db.Where("card_secret_id IN ?", cardSecretIDs).Find(&rows).Error
	return rows, err
}

func (s *Store) CloseWithdrawn(cardSecretIDs []uint, at time.Time) error {
	if len(cardSecretIDs) == 0 {
		return nil
	}
	at = at.UTC()
	if err := s.db.Model(&supplydomain.Item{}).
		Where("card_secret_id IN ? AND status = ?", cardSecretIDs, supplydomain.ItemStatusApproved).
		Updates(map[string]any{
			"status": supplydomain.ItemStatusDelisted,
			// 占用期间收到的下架要求已写入原因；没有原因的就是到期自动下架。
			"status_reason":       gorm.Expr("CASE WHEN COALESCE(status_reason, '') = '' THEN ? ELSE status_reason END", supplydomain.ReasonExpiring),
			"delisted_at":         at,
			"closed_at":           at,
			"delist_requested_at": nil,
			"revision":            gorm.Expr("revision + 1"),
		}).Error; err != nil {
		return err
	}
	closed := s.db.Model(&supplydomain.Item{}).Select("id").
		Where("card_secret_id IN ? AND status = ?", cardSecretIDs, supplydomain.ItemStatusDelisted)
	return s.db.Where("item_id IN (?)", closed).Delete(&supplydomain.Claim{}).Error
}

func (s *Store) PurgeableItems(before time.Time, limit int) ([]supplydomain.Item, error) {
	var rows []supplydomain.Item
	err := s.db.Omit("credential_cipher").
		Where("status IN ? AND closed_at <= ? AND purged_at IS NULL AND NOT "+cardExists("cs.status = ?"),
			supplydomain.ClosedItemStatuses(), before.UTC(), cardsecretdomain.StatusUsed).
		Order("id ASC").Limit(limit).Find(&rows).Error
	return rows, err
}

func (s *Store) PurgeItem(item supplydomain.Item, at time.Time) (bool, error) {
	result := s.db.Model(&supplydomain.Item{}).
		Where("id = ? AND revision = ? AND status IN ? AND purged_at IS NULL AND NOT "+cardExists("cs.status = ?"),
			item.ID, item.Revision, supplydomain.ClosedItemStatuses(), cardsecretdomain.StatusUsed).
		Updates(map[string]any{"credential_cipher": "", "purged_at": at.UTC(), "revision": gorm.Expr("revision + 1")})
	if result.Error != nil || result.RowsAffected == 0 {
		return false, result.Error
	}
	return true, s.db.Where("id = ?", item.PaymentProofID).Delete(&supplydomain.PaymentProof{}).Error
}

// backfillListing 补齐升级前记录的关闭时间与临期天数；重复执行不会改动已有值。
func backfillListing(db *gorm.DB) error {
	if err := db.Model(&supplydomain.Item{}).
		Where("closed_at IS NULL AND status IN ?", supplydomain.ClosedItemStatuses()).
		UpdateColumn("closed_at", gorm.Expr("CASE WHEN delisted_at IS NOT NULL THEN delisted_at WHEN status = ? AND reviewed_at IS NOT NULL THEN reviewed_at ELSE updated_at END",
			supplydomain.ItemStatusRejected)).Error; err != nil {
		return err
	}
	return db.Model(&supplydomain.Spec{}).Where("delist_days IS NULL").
		UpdateColumn("delist_days", supplydomain.DefaultDelistDays).Error
}
