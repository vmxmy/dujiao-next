package gormstore

import (
	"errors"
	"sort"
	"time"

	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"

	"gorm.io/gorm"
)

// claimLookupChunk 避免一次查询带入过多绑定参数。
const claimLookupChunk = 200

func (s *Store) BatchByID(id uint) (*supplydomain.Batch, error) {
	return first[supplydomain.Batch](s.db.Where("id = ?", id))
}

func (s *Store) ListBatches(filter supplycontract.BatchFilter) ([]supplydomain.Batch, int64, error) {
	query := s.db.Model(&supplydomain.Batch{})
	if filter.SupplierID > 0 {
		query = query.Where("supplier_id = ?", filter.SupplierID)
	}
	return findPage[supplydomain.Batch](query, filter.Page, filter.PageSize)
}

func (s *Store) CreateBatch(batch *supplydomain.Batch) error {
	return s.db.Create(batch).Error
}

func (s *Store) BatchStatusCounts(batchIDs []uint) (map[uint]map[string]int, error) {
	counts := make(map[uint]map[string]int, len(batchIDs))
	if len(batchIDs) == 0 {
		return counts, nil
	}
	var rows []struct {
		BatchID uint
		Status  string
		Total   int
	}
	err := s.db.Model(&supplydomain.Item{}).Select("batch_id, status, COUNT(*) AS total").
		Where("batch_id IN ?", batchIDs).Group("batch_id, status").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if counts[row.BatchID] == nil {
			counts[row.BatchID] = make(map[string]int)
		}
		counts[row.BatchID][row.Status] = row.Total
	}
	return counts, nil
}

func (s *Store) ItemByID(id uint) (*supplydomain.Item, error) {
	return first[supplydomain.Item](s.db.Where("id = ?", id))
}

func (s *Store) ListItems(filter supplycontract.ItemFilter) ([]supplydomain.Item, int64, error) {
	query := s.db.Model(&supplydomain.Item{}).Omit("credential_cipher")
	if filter.SupplierID > 0 {
		query = query.Where("supplier_id = ?", filter.SupplierID)
	}
	if filter.BatchID > 0 {
		query = query.Where("batch_id = ?", filter.BatchID)
	}
	if filter.Status != "" {
		query = query.Where("status = ?", filter.Status)
	}
	if filter.DelistRequested {
		query = query.Where("delist_requested_at IS NOT NULL")
	}
	return findPage[supplydomain.Item](query, filter.Page, filter.PageSize)
}

func (s *Store) ClosedItemsByEmailHash(hash string, excludeID uint, limit int) ([]supplydomain.Item, error) {
	var rows []supplydomain.Item
	err := s.db.Omit("credential_cipher").
		Where("primary_email_hash = ? AND id <> ? AND status IN ?", hash, excludeID, supplydomain.ClosedItemStatuses()).
		Order("id DESC").Limit(limit).Find(&rows).Error
	if err != nil {
		return nil, err
	}
	return rows, nil
}

func (s *Store) CreateItem(item *supplydomain.Item) error {
	inserted, err := insertIgnoringConflict(s.db, item)
	if err != nil {
		return err
	}
	if !inserted {
		return supplycontract.ErrProofReused
	}
	return nil
}

func (s *Store) UpdateItem(item supplydomain.Item) (bool, error) {
	expected := item.Revision
	item.Revision = expected + 1
	result := s.db.Model(&supplydomain.Item{}).
		Where("id = ? AND revision = ?", item.ID, expected).
		Select("*").Omit("id", "created_at").Updates(&item)
	return result.RowsAffected == 1, result.Error
}

func (s *Store) DelistUnsoldItems(scope supplycontract.DelistScope, delisting supplycontract.Delisting) (int64, error) {
	query, err := scoped(s.db.Model(&supplydomain.Item{}), scope)
	if err != nil {
		return 0, err
	}
	result := query.Where("status IN ?", supplydomain.UnsoldItemStatuses()).Updates(map[string]any{
		"status":              supplydomain.ItemStatusDelisted,
		"status_reason":       delisting.Reason,
		"delisted_by":         delisting.AdminID,
		"delisted_at":         delisting.At,
		"delist_requested_at": nil,
		"revision":            gorm.Expr("revision + 1"),
	})
	return result.RowsAffected, result.Error
}

func (s *Store) ExistingClaims(claims []supplydomain.Claim) ([]supplydomain.Claim, error) {
	hashes := make([]string, 0, len(claims))
	for _, claim := range claims {
		hashes = append(hashes, claim.Hash)
	}
	var existing []supplydomain.Claim
	for start := 0; start < len(hashes); start += claimLookupChunk {
		var rows []supplydomain.Claim
		chunk := hashes[start:min(start+claimLookupChunk, len(hashes))]
		if err := s.db.Where("hash IN ?", chunk).Find(&rows).Error; err != nil {
			return nil, err
		}
		existing = append(existing, rows...)
	}
	return existing, nil
}

// CreateClaims 按固定顺序逐条写入，避免两个重叠批次在 PostgreSQL 上互相等待而死锁。
func (s *Store) CreateClaims(claims []supplydomain.Claim) error {
	ordered := append([]supplydomain.Claim(nil), claims...)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].Hash == ordered[j].Hash {
			return ordered[i].Kind < ordered[j].Kind
		}
		return ordered[i].Hash < ordered[j].Hash
	})
	for i := range ordered {
		inserted, err := insertIgnoringConflict(s.db, &ordered[i])
		if err != nil {
			return err
		}
		if !inserted {
			return supplycontract.ErrDuplicate
		}
	}
	return nil
}

func (s *Store) ReleaseItemClaims(itemID uint) error {
	return s.db.Where("item_id = ?", itemID).Delete(&supplydomain.Claim{}).Error
}

func (s *Store) ReleaseClosedClaims(scope supplycontract.DelistScope) error {
	closed, err := scoped(s.db.Model(&supplydomain.Item{}).Select("id"), scope)
	if err != nil {
		return err
	}
	closed = closed.Where("status IN ?", supplydomain.ClosedItemStatuses())
	return s.db.Where("item_id IN (?)", closed).Delete(&supplydomain.Claim{}).Error
}

// scoped 拒绝没有范围的批量操作，防止误下架全部库存。
func scoped(query *gorm.DB, scope supplycontract.DelistScope) (*gorm.DB, error) {
	switch {
	case scope.SupplierID > 0 && scope.BatchID == 0:
		return query.Where("supplier_id = ?", scope.SupplierID), nil
	case scope.BatchID > 0 && scope.SupplierID == 0:
		return query.Where("batch_id = ?", scope.BatchID), nil
	default:
		return nil, errors.New("supply: delist scope must name exactly one supplier or batch")
	}
}

func (s *Store) ProofByID(id uint) (*supplydomain.PaymentProof, error) {
	return first[supplydomain.PaymentProof](s.db.Where("id = ?", id))
}

func (s *Store) OwnedProofIDs(supplierID uint, ids []uint) ([]uint, error) {
	var owned []uint
	err := s.db.Model(&supplydomain.PaymentProof{}).
		Where("supplier_id = ? AND id IN ?", supplierID, ids).Pluck("id", &owned).Error
	return owned, err
}

func (s *Store) UsedProofIDs(ids []uint) ([]uint, error) {
	var used []uint
	err := s.db.Model(&supplydomain.Item{}).
		Where("payment_proof_id IN ?", ids).Pluck("payment_proof_id", &used).Error
	return used, err
}

func (s *Store) CreateProof(proof *supplydomain.PaymentProof) error {
	return s.db.Create(proof).Error
}

func (s *Store) CountUnusedProofs(supplierID uint) (int64, error) {
	var count int64
	err := s.unusedProofs(supplierID).Count(&count).Error
	return count, err
}

func (s *Store) DeleteUnusedProofs(supplierID uint, before time.Time) error {
	return s.unusedProofs(supplierID).Where("created_at < ?", before).
		Delete(&supplydomain.PaymentProof{}).Error
}

func (s *Store) unusedProofs(supplierID uint) *gorm.DB {
	return s.db.Model(&supplydomain.PaymentProof{}).
		Where("supplier_id = ? AND NOT EXISTS (SELECT 1 FROM account_items WHERE account_items.payment_proof_id = supply_payment_proofs.id)", supplierID)
}
