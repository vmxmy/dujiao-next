package contract

import (
	"time"

	cardsecretdomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
)

// Repository 持久化卡密库存并提供订单占用所需的原子状态迁移。
type Repository interface {
	CreateBatch(items []cardsecretdomain.Secret) error
	List(filter ListFilter) ([]cardsecretdomain.Secret, int64, error)
	ListIDs(filter ListFilter) ([]uint, error)
	ListByIDs(ids []uint) ([]cardsecretdomain.Secret, error)
	// ListByIDsWithDeleted 与 ListByIDs 相同，但软删除的行也返回（DeletedAt 非空），供需要判断卡密去向的调用方使用。
	ListByIDsWithDeleted(ids []uint) ([]cardsecretdomain.Secret, error)
	ListIDsByBatchID(batchID uint) ([]uint, error)
	CountByBatchIDs(batchIDs []uint) ([]BatchStatusCount, error)
	ListByOrderAndStatus(orderID uint, status string) ([]cardsecretdomain.Secret, error)
	ListAvailableByProduct(productID, skuID uint, limit int) ([]cardsecretdomain.Secret, error)
	ListAvailableByProductForUpdate(productID, skuID uint, limit int) ([]cardsecretdomain.Secret, error)
	ListAvailableByProductBatchForUpdate(productID, skuID, batchID uint, limit int) ([]cardsecretdomain.Secret, error)
	GetByID(id uint) (*cardsecretdomain.Secret, error)
	Update(secret *cardsecretdomain.Secret) error
	BatchUpdateStatus(ids []uint, status string, updatedAt time.Time) (int64, error)
	BatchDeleteByIDs(ids []uint) (int64, error)
	// ListAvailableBySource 列出来自指定批次来源、仍在售（available 且未软删）的卡密，按 id 升序做 keyset 分页。
	ListAvailableBySource(source string, afterID uint, limit int) ([]cardsecretdomain.Secret, error)
	// WithdrawAvailable 只对仍是 available 的卡密做条件软删并返回实际下架的 id；reserved、used 与已删除的行不会被改动，
	// 与订单路径的 Reserve 同为条件更新，二者互斥。
	WithdrawAvailable(ids []uint, at time.Time) ([]uint, error)
	CountByProduct(productID, skuID uint) (int64, int64, int64, error)
	CountAvailable(productID, skuID uint) (int64, error)
	CountAvailableByProductIDs(productIDs []uint) (map[uint]int64, error)
	CountReserved(productID, skuID uint) (int64, error)
	CountStockByProductIDs(productIDs []uint) ([]SKUStockCount, error)
	Reserve(ids []uint, orderID uint, reservedAt time.Time) (int64, error)
	// ReleaseByOrder 释放订单占用。待下架或已过可售期限的行不回到可售，而是直接撤下并返回其 id。
	ReleaseByOrder(orderID uint) ([]uint, error)
	// ReleaseAccountsByOrder 与 ReleaseByOrder 相同，但只处理成品号，普通卡密保持原样。
	ReleaseAccountsByOrder(orderID uint) ([]uint, error)
	// WithdrawReserved 把订单占用的指定行释放并直接撤下，不回到可售；行数不符时返回 false。
	WithdrawReserved(orderID uint, ids []uint, at time.Time) (bool, error)
	MarkUsed(ids []uint, orderID uint, usedAt time.Time) (int64, error)
	DeleteByProduct(productID uint) error
}

// AccountStock 是供货模块上架与下架成品号所需的库存端口，必须在事务句柄上使用。
type AccountStock interface {
	// LockByIDs 按 id 顺序锁定并返回卡密行，包含已软删除的行。
	LockByIDs(ids []uint) ([]cardsecretdomain.Secret, error)
	CreateBatch(items []cardsecretdomain.Secret) error
	WithdrawAvailable(ids []uint, at time.Time) ([]uint, error)
	// RequestWithdraw 把仍被订单占用的行记为待下架，订单释放时由 ReleaseByOrder 撤下。
	RequestWithdraw(ids []uint, at time.Time) error
	// SetSaleEndsAt 调整未售出行的可售截止时间。
	SetSaleEndsAt(id uint, saleEndsAt time.Time) error
	// ListSaleEnded 列出已过可售期限、没有被占用的成品号行。
	ListSaleEnded(now time.Time, limit int) ([]uint, error)
	// CountPlainStock 统计 SKU 上可用或被占用的普通卡密。
	CountPlainStock(skuID uint) (int64, error)
}

// BatchRepository 持久化卡密导入批次。
type BatchRepository interface {
	Create(batch *cardsecretdomain.Batch) error
	GetByID(id uint) (*cardsecretdomain.Batch, error)
	ListByProduct(productID, skuID uint, page, pageSize int) ([]cardsecretdomain.Batch, int64, error)
	DeleteByProduct(productID uint) error
}

// UnitOfWork 在同一事务中暴露库存与批次端口。
type UnitOfWork interface {
	Transaction(fn func(secrets Repository, batches BatchRepository) error) error
}

type ProductRepository interface {
	GetByID(id string) (*productdomain.Product, error)
}

type ProductSKURepository interface {
	ListByProduct(productID uint, includeInactive bool) ([]productdomain.ProductSKU, error)
	GetByID(id uint) (*productdomain.ProductSKU, error)
	GetByProductAndCode(productID uint, skuCode string) (*productdomain.ProductSKU, error)
}
