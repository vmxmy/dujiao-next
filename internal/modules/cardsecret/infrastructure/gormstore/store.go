package gormstore

import (
	"errors"
	"slices"
	"strings"
	"time"

	cardsecretcontract "github.com/dujiao-next/internal/modules/cardsecret/contract"
	cardsecretdomain "github.com/dujiao-next/internal/modules/cardsecret/domain"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Store 是卡密库存端口的 GORM 实现。
type Store struct {
	db    *gorm.DB
	guard StockGuard
}

// StockGuard 在普通卡密进入可售库存前、在同一事务内检查目标 SKU；返回错误时不写入。
type StockGuard func(tx *gorm.DB, skuIDs []uint) error

var (
	_ cardsecretcontract.Repository = (*Store)(nil)
	_ cardsecretcontract.UnitOfWork = (*Store)(nil)

	_ cardsecretcontract.AccountStock = (*Store)(nil)
)

// sellable 排除已过可售期限的行。不能只依赖定时下架：两次任务之间到期的号也不能卖。
const sellable = "status = ? AND deleted_at IS NULL AND (sale_ends_at IS NULL OR sale_ends_at > ?)"

func New(db *gorm.DB) *Store {
	return &Store{db: db}
}

// WithStockGuard 返回带入库检查的副本；所有会写入普通卡密的装配都应使用它。
func (r *Store) WithStockGuard(guard StockGuard) *Store {
	return &Store{db: r.db, guard: guard}
}

// BindTx 将库存端口绑定到调用方事务，不暴露具体 Store 类型。
func (r *Store) BindTx(tx *gorm.DB) cardsecretcontract.Repository {
	if tx == nil {
		return r
	}
	return &Store{db: tx, guard: r.guard}
}

// Transaction 为卡密与批次写入提供同一事务中的模块端口。
func (r *Store) Transaction(fn func(cardsecretcontract.Repository, cardsecretcontract.BatchRepository) error) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		return fn(&Store{db: tx, guard: r.guard}, NewBatch(tx))
	})
}

// CreateBatch 批量创建卡密
func (r *Store) CreateBatch(items []cardsecretdomain.Secret) error {
	if len(items) == 0 {
		return nil
	}
	plainSKUs := make([]uint, 0, 1)
	for _, item := range items {
		if item.Kind == cardsecretdomain.KindCard && !slices.Contains(plainSKUs, item.SKUID) {
			plainSKUs = append(plainSKUs, item.SKUID)
		}
	}
	return r.guarded(plainSKUs, func(db *gorm.DB) error {
		return db.CreateInBatches(&items, 200).Error
	})
}

// guarded 在同一事务内先检查 SKU 再写入。
func (r *Store) guarded(plainSKUs []uint, write func(db *gorm.DB) error) error {
	if r.guard == nil || len(plainSKUs) == 0 {
		return write(r.db)
	}
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := r.guard(tx, plainSKUs); err != nil {
			return err
		}
		return write(tx)
	})
}

func (r *Store) buildListQuery(filter cardsecretcontract.ListFilter) *gorm.DB {
	query := r.db.Model(&cardsecretdomain.Secret{}).
		Where("card_secrets.deleted_at IS NULL").
		Preload("Batch", "deleted_at IS NULL")
	if filter.ProductID > 0 {
		query = query.Where("card_secrets.product_id = ?", filter.ProductID)
	}
	if filter.SKUID > 0 {
		query = query.Where("card_secrets.sku_id = ?", filter.SKUID)
	}
	if status := strings.TrimSpace(filter.Status); status != "" {
		query = query.Where("card_secrets.status = ?", status)
	}
	if filter.BatchID > 0 {
		query = query.Where("card_secrets.batch_id = ?", filter.BatchID)
	}
	if secret := strings.TrimSpace(filter.Secret); secret != "" {
		query = query.Where("LOWER(card_secrets.secret) LIKE LOWER(?)", "%"+secret+"%")
	}
	if batchNo := strings.TrimSpace(filter.BatchNo); batchNo != "" {
		query = query.Joins("LEFT JOIN card_secret_batches ON card_secret_batches.id = card_secrets.batch_id").
			Where("card_secret_batches.deleted_at IS NULL AND LOWER(card_secret_batches.batch_no) LIKE LOWER(?)", "%"+batchNo+"%")
	}
	return query
}

// List 查询卡密列表
func (r *Store) List(filter cardsecretcontract.ListFilter) ([]cardsecretdomain.Secret, int64, error) {
	if filter.ProductID == 0 && filter.SKUID > 0 {
		return nil, 0, errors.New("invalid product id")
	}
	query := r.buildListQuery(filter)

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if filter.PageSize > 0 {
		page := filter.Page
		if page < 1 {
			page = 1
		}
		query = query.Offset((page - 1) * filter.PageSize).Limit(filter.PageSize)
	}

	var items []cardsecretdomain.Secret
	if err := query.Order("card_secrets.id asc").Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// ListIDs 按筛选条件查询普通卡密 ID 列表，供批量修改、删除与导出使用，不含成品号
func (r *Store) ListIDs(filter cardsecretcontract.ListFilter) ([]uint, error) {
	query := r.buildListQuery(filter).Where("card_secrets.kind = ?", cardsecretdomain.KindCard)
	var ids []uint
	if err := query.Order("card_secrets.id asc").Pluck("card_secrets.id", &ids).Error; err != nil {
		return nil, err
	}
	return ids, nil
}

// ListByIDs 按 ID 列表查询卡密
func (r *Store) ListByIDs(ids []uint) ([]cardsecretdomain.Secret, error) {
	if len(ids) == 0 {
		return []cardsecretdomain.Secret{}, nil
	}
	var items []cardsecretdomain.Secret
	if err := r.db.Where("id IN ? AND deleted_at IS NULL", ids).Order("id asc").Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

// ListByIDsWithDeleted 按 ID 列表查询卡密，包含已软删除的行
func (r *Store) ListByIDsWithDeleted(ids []uint) ([]cardsecretdomain.Secret, error) {
	if len(ids) == 0 {
		return []cardsecretdomain.Secret{}, nil
	}
	var items []cardsecretdomain.Secret
	if err := r.db.Where("id IN ?", ids).Order("id asc").Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

// ListIDsByBatchID 按批次查询卡密 ID
func (r *Store) ListIDsByBatchID(batchID uint) ([]uint, error) {
	if batchID == 0 {
		return []uint{}, nil
	}
	var ids []uint
	if err := r.db.Model(&cardsecretdomain.Secret{}).Where("batch_id = ? AND deleted_at IS NULL", batchID).Order("id asc").Pluck("id", &ids).Error; err != nil {
		return nil, err
	}
	return ids, nil
}

// CountByBatchIDs 统计多个批次下各状态的实时数量
func (r *Store) CountByBatchIDs(batchIDs []uint) ([]cardsecretcontract.BatchStatusCount, error) {
	if len(batchIDs) == 0 {
		return []cardsecretcontract.BatchStatusCount{}, nil
	}
	var rows []cardsecretcontract.BatchStatusCount
	if err := r.db.Model(&cardsecretdomain.Secret{}).
		Select("batch_id, status, COUNT(*) as total").
		Where("batch_id IN ? AND deleted_at IS NULL", batchIDs).
		Group("batch_id, status").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// ListByOrderAndStatus 按订单与状态获取卡密
func (r *Store) ListByOrderAndStatus(orderID uint, status string) ([]cardsecretdomain.Secret, error) {
	if orderID == 0 {
		return nil, errors.New("invalid order id")
	}
	query := r.db.Model(&cardsecretdomain.Secret{}).Where("order_id = ? AND deleted_at IS NULL", orderID)
	if status != "" {
		query = query.Where("status = ?", status)
	}
	var items []cardsecretdomain.Secret
	if err := query.Order("id asc").Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

// ListAvailableByProduct 在事务中按 product_id + (可选)sku_id + status=available 列出
// 最多 limit 条卡密,按 id 升序。
func (r *Store) ListAvailableByProduct(productID, skuID uint, limit int) ([]cardsecretdomain.Secret, error) {
	if productID == 0 || limit <= 0 {
		return nil, nil
	}
	query := r.db.Where("product_id = ? AND "+sellable, productID, cardsecretdomain.StatusAvailable, time.Now().UTC())
	if skuID > 0 {
		query = query.Where("sku_id = ?", skuID)
	}
	var rows []cardsecretdomain.Secret
	if err := query.Order("id asc").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// ListAvailableByProductForUpdate 加 FOR UPDATE 行锁的版本(用于事务内扣库存)。
func (r *Store) ListAvailableByProductForUpdate(productID, skuID uint, limit int) ([]cardsecretdomain.Secret, error) {
	if productID == 0 || limit <= 0 {
		return nil, nil
	}
	query := r.db.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("product_id = ? AND "+sellable, productID, cardsecretdomain.StatusAvailable, time.Now().UTC())
	if skuID > 0 {
		query = query.Where("sku_id = ?", skuID)
	}
	var rows []cardsecretdomain.Secret
	if err := query.Order("id asc").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// ListAvailableByProductBatchForUpdate 按商品/SKU/批次锁定可用普通卡密，供导出使用，不含成品号。
func (r *Store) ListAvailableByProductBatchForUpdate(productID, skuID, batchID uint, limit int) ([]cardsecretdomain.Secret, error) {
	if productID == 0 || limit <= 0 {
		return nil, nil
	}
	query := r.db.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("product_id = ? AND status = ? AND kind = ? AND deleted_at IS NULL", productID, cardsecretdomain.StatusAvailable, cardsecretdomain.KindCard)
	if skuID > 0 {
		query = query.Where("sku_id = ?", skuID)
	}
	if batchID > 0 {
		query = query.Where("batch_id = ?", batchID)
	}
	var rows []cardsecretdomain.Secret
	if err := query.Order("id asc").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// GetByID 根据 ID 获取卡密
func (r *Store) GetByID(id uint) (*cardsecretdomain.Secret, error) {
	var secret cardsecretdomain.Secret
	if err := r.db.Where("deleted_at IS NULL").First(&secret, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &secret, nil
}

// Update 更新普通卡密
func (r *Store) Update(secret *cardsecretdomain.Secret) error {
	if secret.Kind != cardsecretdomain.KindCard {
		return cardsecretcontract.ErrAccountManaged
	}
	var plainSKUs []uint
	if secret.Status == cardsecretdomain.StatusAvailable {
		plainSKUs = []uint{secret.SKUID}
	}
	return r.guarded(plainSKUs, func(db *gorm.DB) error {
		return db.Save(secret).Error
	})
}

// BatchUpdateStatus 批量更新普通卡密状态，成品号行不受影响
func (r *Store) BatchUpdateStatus(ids []uint, status string, updatedAt time.Time) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	if updatedAt.IsZero() {
		updatedAt = time.Now().UTC()
	}
	updatedAt = updatedAt.UTC()
	var plainSKUs []uint
	if status == cardsecretdomain.StatusAvailable && r.guard != nil {
		if err := r.db.Model(&cardsecretdomain.Secret{}).
			Where("id IN ? AND kind = ? AND status <> ? AND deleted_at IS NULL", ids, cardsecretdomain.KindCard, status).
			Distinct().Pluck("sku_id", &plainSKUs).Error; err != nil {
			return 0, err
		}
	}
	var affected int64
	err := r.guarded(plainSKUs, func(db *gorm.DB) error {
		result := db.Model(&cardsecretdomain.Secret{}).
			Where("id IN ? AND kind = ? AND deleted_at IS NULL", ids, cardsecretdomain.KindCard).
			Updates(map[string]interface{}{
				"status":     status,
				"updated_at": updatedAt,
			})
		affected = result.RowsAffected
		return result.Error
	})
	return affected, err
}

// BatchDeleteByIDs 批量删除普通卡密，成品号行不受影响
func (r *Store) BatchDeleteByIDs(ids []uint) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	now := time.Now().UTC()
	result := r.db.Model(&cardsecretdomain.Secret{}).
		Where("id IN ? AND kind = ? AND deleted_at IS NULL", ids, cardsecretdomain.KindCard).
		Updates(map[string]interface{}{"deleted_at": now, "updated_at": now})
	return result.RowsAffected, result.Error
}

func (r *Store) ListAvailableBySource(source string, afterID uint, limit int) ([]cardsecretdomain.Secret, error) {
	var items []cardsecretdomain.Secret
	err := r.db.Model(&cardsecretdomain.Secret{}).
		Joins("JOIN card_secret_batches ON card_secret_batches.id = card_secrets.batch_id AND card_secret_batches.deleted_at IS NULL").
		Where("card_secret_batches.source = ? AND card_secrets.status = ? AND card_secrets.deleted_at IS NULL AND card_secrets.id > ?",
			source, cardsecretdomain.StatusAvailable, afterID).
		Order("card_secrets.id ASC").Limit(limit).Find(&items).Error
	if err != nil {
		return nil, err
	}
	return items, nil
}

func (r *Store) WithdrawAvailable(ids []uint, at time.Time) ([]uint, error) {
	if at.IsZero() {
		at = time.Now()
	}
	at = at.UTC()
	withdrawn := make([]uint, 0, len(ids))
	for _, id := range ids {
		result := r.db.Model(&cardsecretdomain.Secret{}).
			Where("id = ? AND status = ? AND deleted_at IS NULL", id, cardsecretdomain.StatusAvailable).
			Updates(map[string]interface{}{"deleted_at": at, "updated_at": at})
		if result.Error != nil {
			return nil, result.Error
		}
		if result.RowsAffected > 0 {
			withdrawn = append(withdrawn, id)
		}
	}
	return withdrawn, nil
}

// DeleteByProduct 删除指定商品下的所有卡密
func (r *Store) DeleteByProduct(productID uint) error {
	if productID == 0 {
		return errors.New("invalid product id")
	}
	now := time.Now().UTC()
	return r.db.Model(&cardsecretdomain.Secret{}).
		Where("product_id = ? AND deleted_at IS NULL", productID).
		Updates(map[string]interface{}{"deleted_at": now, "updated_at": now}).Error
}

// CountByProduct 统计库存数量（总/可用/已用）
func (r *Store) CountByProduct(productID, skuID uint) (int64, int64, int64, error) {
	if productID == 0 {
		return 0, 0, 0, errors.New("invalid product id")
	}

	buildQuery := func() *gorm.DB {
		query := r.db.Model(&cardsecretdomain.Secret{}).Where("product_id = ? AND deleted_at IS NULL", productID)
		if skuID > 0 {
			query = query.Where("sku_id = ?", skuID)
		}
		return query
	}

	var total int64
	if err := buildQuery().Count(&total).Error; err != nil {
		return 0, 0, 0, err
	}

	var available int64
	if err := buildQuery().Where("status = ?", cardsecretdomain.StatusAvailable).
		Count(&available).Error; err != nil {
		return 0, 0, 0, err
	}

	var used int64
	if err := buildQuery().Where("status = ?", cardsecretdomain.StatusUsed).
		Count(&used).Error; err != nil {
		return 0, 0, 0, err
	}
	return total, available, used, nil
}

// CountAvailable 统计可用库存
func (r *Store) CountAvailable(productID, skuID uint) (int64, error) {
	if productID == 0 {
		return 0, errors.New("invalid product id")
	}
	query := r.db.Model(&cardsecretdomain.Secret{}).
		Where("product_id = ? AND "+sellable, productID, cardsecretdomain.StatusAvailable, time.Now().UTC())
	if skuID > 0 {
		query = query.Where("sku_id = ?", skuID)
	}
	var count int64
	if err := query.
		Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

// CountAvailableByProductIDs 批量统计可用库存
func (r *Store) CountAvailableByProductIDs(productIDs []uint) (map[uint]int64, error) {
	result := make(map[uint]int64)
	if len(productIDs) == 0 {
		return result, nil
	}

	type countRow struct {
		ProductID uint
		Total     int64
	}

	var rows []countRow
	if err := r.db.Model(&cardsecretdomain.Secret{}).
		Select("product_id, COUNT(*) as total").
		Where("product_id IN ? AND "+sellable, productIDs, cardsecretdomain.StatusAvailable, time.Now().UTC()).
		Group("product_id").
		Scan(&rows).Error; err != nil {
		return nil, err
	}

	for _, row := range rows {
		result[row.ProductID] = row.Total
	}

	return result, nil
}

// CountStockByProductIDs 批量获取商品的 SKUs 的各状态卡密数量；已过可售期限的行不计入可用
func (r *Store) CountStockByProductIDs(productIDs []uint) ([]cardsecretcontract.SKUStockCount, error) {
	return r.countStock(productIDs, r.db)
}

// CountPlainStockByProductIDs 与 CountStockByProductIDs 相同，但不含成品号，供主站以外的销售渠道使用
func (r *Store) CountPlainStockByProductIDs(productIDs []uint) ([]cardsecretcontract.SKUStockCount, error) {
	return r.countStock(productIDs, r.db.Where("kind = ?", cardsecretdomain.KindCard))
}

func (r *Store) countStock(productIDs []uint, scope *gorm.DB) ([]cardsecretcontract.SKUStockCount, error) {
	if len(productIDs) == 0 {
		return []cardsecretcontract.SKUStockCount{}, nil
	}

	var rows []cardsecretcontract.SKUStockCount
	if err := scope.Model(&cardsecretdomain.Secret{}).
		Select("product_id, sku_id, status, COUNT(*) as total").
		Where("product_id IN ? AND deleted_at IS NULL AND NOT (status = ? AND sale_ends_at IS NOT NULL AND sale_ends_at <= ?)",
			productIDs, cardsecretdomain.StatusAvailable, time.Now().UTC()).
		Group("product_id, sku_id, status").
		Scan(&rows).Error; err != nil {
		return nil, err
	}

	return rows, nil
}

// CountReserved 统计占用库存
func (r *Store) CountReserved(productID, skuID uint) (int64, error) {
	if productID == 0 {
		return 0, errors.New("invalid product id")
	}
	query := r.db.Model(&cardsecretdomain.Secret{}).
		Where("product_id = ? AND status = ? AND deleted_at IS NULL", productID, cardsecretdomain.StatusReserved)
	if skuID > 0 {
		query = query.Where("sku_id = ?", skuID)
	}
	var count int64
	if err := query.
		Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

// Reserve 占用卡密库存
func (r *Store) Reserve(ids []uint, orderID uint, reservedAt time.Time) (int64, error) {
	if len(ids) == 0 || orderID == 0 {
		return 0, nil
	}
	reservedAt = reservedAt.UTC()
	result := r.db.Model(&cardsecretdomain.Secret{}).
		Where("id IN ? AND "+sellable, ids, cardsecretdomain.StatusAvailable, reservedAt).
		Updates(map[string]interface{}{
			"status":      cardsecretdomain.StatusReserved,
			"order_id":    orderID,
			"reserved_at": reservedAt,
			"updated_at":  reservedAt,
		})
	return result.RowsAffected, result.Error
}

// ReleaseByOrder 释放占用库存，返回因待下架或已过可售期限而直接撤下的行
func (r *Store) ReleaseByOrder(orderID uint) ([]uint, error) {
	return r.release(orderID, "")
}

// ReleaseAccountsByOrder 只释放订单占用的成品号
func (r *Store) ReleaseAccountsByOrder(orderID uint) ([]uint, error) {
	return r.release(orderID, cardsecretdomain.KindAccount)
}

func (r *Store) release(orderID uint, kind string) ([]uint, error) {
	if orderID == 0 {
		return nil, nil
	}
	now := time.Now().UTC()
	reserved := func() *gorm.DB {
		query := r.db.Model(&cardsecretdomain.Secret{}).
			Where("order_id = ? AND status = ? AND deleted_at IS NULL", orderID, cardsecretdomain.StatusReserved)
		if kind != "" {
			query = query.Where("kind = ?", kind)
		}
		return query
	}
	freed := map[string]interface{}{
		"status":      cardsecretdomain.StatusAvailable,
		"order_id":    nil,
		"reserved_at": nil,
		"updated_at":  now,
	}
	if err := reserved().
		Where("withdraw_requested_at IS NULL AND (sale_ends_at IS NULL OR sale_ends_at > ?)", now).
		Updates(freed).Error; err != nil {
		return nil, err
	}
	// 条件更新之后仍被占用的行都不能再卖：释放的同时撤下，中间不会出现可售的瞬间。
	var withdrawn []uint
	if err := reserved().Order("id ASC").Pluck("id", &withdrawn).Error; err != nil || len(withdrawn) == 0 {
		return nil, err
	}
	freed["deleted_at"] = now
	if err := reserved().Where("id IN ?", withdrawn).Updates(freed).Error; err != nil {
		return nil, err
	}
	return withdrawn, nil
}

func (r *Store) WithdrawReserved(orderID uint, ids []uint, at time.Time) (bool, error) {
	at = at.UTC()
	result := r.db.Model(&cardsecretdomain.Secret{}).
		Where("id IN ? AND order_id = ? AND status = ? AND deleted_at IS NULL", ids, orderID, cardsecretdomain.StatusReserved).
		Updates(map[string]interface{}{
			"status": cardsecretdomain.StatusAvailable, "order_id": nil, "reserved_at": nil, "deleted_at": at, "updated_at": at,
		})
	return result.RowsAffected == int64(len(ids)), result.Error
}

func (r *Store) LockByIDs(ids []uint) ([]cardsecretdomain.Secret, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var rows []cardsecretdomain.Secret
	if err := r.db.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id IN ?", ids).Order("id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

func (r *Store) RequestWithdraw(ids []uint, at time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	return r.db.Model(&cardsecretdomain.Secret{}).
		Where("id IN ? AND status = ? AND deleted_at IS NULL", ids, cardsecretdomain.StatusReserved).
		Updates(map[string]interface{}{"withdraw_requested_at": at.UTC(), "updated_at": at.UTC()}).Error
}

func (r *Store) SetSaleEndsAt(id uint, saleEndsAt time.Time) error {
	return r.db.Model(&cardsecretdomain.Secret{}).
		Where("id = ? AND kind = ? AND status <> ? AND deleted_at IS NULL", id, cardsecretdomain.KindAccount, cardsecretdomain.StatusUsed).
		Updates(map[string]interface{}{"sale_ends_at": saleEndsAt.UTC(), "updated_at": time.Now().UTC()}).Error
}

func (r *Store) ListSaleEnded(now time.Time, limit int) ([]uint, error) {
	var ids []uint
	err := r.db.Model(&cardsecretdomain.Secret{}).
		Where("kind = ? AND status = ? AND sale_ends_at <= ? AND deleted_at IS NULL",
			cardsecretdomain.KindAccount, cardsecretdomain.StatusAvailable, now.UTC()).
		Order("id ASC").Limit(limit).Pluck("id", &ids).Error
	return ids, err
}

func (r *Store) CountPlainStock(skuID uint) (int64, error) {
	var count int64
	err := r.db.Model(&cardsecretdomain.Secret{}).
		Where("sku_id = ? AND kind = ? AND status IN ? AND deleted_at IS NULL", skuID, cardsecretdomain.KindCard,
			[]string{cardsecretdomain.StatusAvailable, cardsecretdomain.StatusReserved}).
		Count(&count).Error
	return count, err
}

// MarkUsed 标记卡密已使用
func (r *Store) MarkUsed(ids []uint, orderID uint, usedAt time.Time) (int64, error) {
	if len(ids) == 0 || orderID == 0 {
		return 0, nil
	}
	usedAt = usedAt.UTC()
	result := r.db.Model(&cardsecretdomain.Secret{}).
		Where("id IN ? AND status IN ? AND (order_id IS NULL OR order_id = ?) AND deleted_at IS NULL", ids, []string{cardsecretdomain.StatusAvailable, cardsecretdomain.StatusReserved}, orderID).
		Updates(map[string]interface{}{
			"status":      cardsecretdomain.StatusUsed,
			"order_id":    orderID,
			"used_at":     usedAt,
			"reserved_at": nil,
			"updated_at":  usedAt,
		})
	return result.RowsAffected, result.Error
}
