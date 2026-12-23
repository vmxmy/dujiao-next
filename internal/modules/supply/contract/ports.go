package contract

import (
	"time"

	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
)

// SupplierFilter 是后台供应商列表的查询条件。
type SupplierFilter struct {
	Status   string
	Keyword  string
	Page     int
	PageSize int
}

// BatchFilter 是供货批次的查询条件；供应商端必须带 SupplierID。
type BatchFilter struct {
	SupplierID uint
	Page       int
	PageSize   int
}

// ItemFilter 是成品号的查询条件；供应商端必须带 SupplierID。
type ItemFilter struct {
	SupplierID      uint
	BatchID         uint
	Status          string
	DelistRequested bool
	Page            int
	PageSize        int
}

// AccessLogFilter 是查看凭据记录的查询条件。
type AccessLogFilter struct {
	ItemID   uint
	Page     int
	PageSize int
}

// DelistScope 指定批量下架的范围，两者必须恰好填写一个。
type DelistScope struct {
	SupplierID uint
	BatchID    uint
}

// Delisting 记录谁在何时因为什么原因下架。
type Delisting struct {
	AdminID uint
	Reason  string
	At      time.Time
}

// AccountTypeStore 读取字段模板。
type AccountTypeStore interface {
	ListAccountTypes() ([]supplydomain.AccountType, error)
	LatestAccountType(code string) (*supplydomain.AccountType, error)
	AccountTypesByIDs(ids []uint) ([]supplydomain.AccountType, error)
}

// SupplierStore 持久化供应商；查不到时返回 nil, nil。
type SupplierStore interface {
	SelfSupplier() (*supplydomain.Supplier, error)
	SupplierByID(id uint) (*supplydomain.Supplier, error)
	SupplierByUserID(userID uint) (*supplydomain.Supplier, error)
	SuppliersByIDs(ids []uint) ([]supplydomain.Supplier, error)
	ListSuppliers(filter SupplierFilter) ([]supplydomain.Supplier, int64, error)
	// CreateSupplier 在用户已经是供应商时返回 ErrSupplierExists。
	CreateSupplier(supplier *supplydomain.Supplier) error
	UpdateSupplierProfile(id uint, name, note string) error
	SetSupplierStatus(id uint, status string, disabledAt *time.Time) error
	// LockActiveSupplier 在事务内占住供应商行，使提交与停用互斥；供应商已停用时返回 false。
	LockActiveSupplier(id uint) (bool, error)
}

// SpecStore 持久化可供货规格。
type SpecStore interface {
	SpecByID(id uint) (*supplydomain.Spec, error)
	ListSpecs(enabledOnly bool) ([]supplydomain.Spec, error)
	// CreateSpec 在 SKU 已开放供货时返回 ErrSpecExists。
	CreateSpec(spec *supplydomain.Spec) error
	UpdateSpec(id uint, accountTypeCode string, enabled bool) error
}

// BatchStore 持久化供货批次。
type BatchStore interface {
	BatchByID(id uint) (*supplydomain.Batch, error)
	ListBatches(filter BatchFilter) ([]supplydomain.Batch, int64, error)
	CreateBatch(batch *supplydomain.Batch) error
	// BatchStatusCounts 按批次统计各状态数量。
	BatchStatusCounts(batchIDs []uint) (map[uint]map[string]int, error)
}

// ItemStore 持久化成品号及其占用；查不到时返回 nil, nil。
type ItemStore interface {
	ItemByID(id uint) (*supplydomain.Item, error)
	ListItems(filter ItemFilter) ([]supplydomain.Item, int64, error)
	// ClosedItemsByEmailHash 返回同一主邮箱已驳回、撤回或下架的历史记录。
	ClosedItemsByEmailHash(hash string, excludeID uint, limit int) ([]supplydomain.Item, error)
	// CreateItem 在付款凭证已被引用时返回 ErrProofReused。
	CreateItem(item *supplydomain.Item) error
	// UpdateItem 以 item.Revision 为乐观锁整行更新并递增版本号；返回 false 表示记录已被别人改过。
	UpdateItem(item supplydomain.Item) (bool, error)
	// DelistUnsoldItems 下架范围内的未售成品号并返回数量。
	DelistUnsoldItems(scope DelistScope, delisting Delisting) (int64, error)
	// ExistingClaims 返回已被占用的键。
	ExistingClaims(claims []supplydomain.Claim) ([]supplydomain.Claim, error)
	// CreateClaims 在任意一条撞上唯一约束时返回 ErrDuplicate。
	CreateClaims(claims []supplydomain.Claim) error
	ReleaseItemClaims(itemID uint) error
	// ReleaseClosedClaims 释放范围内所有已关闭成品号的占用。
	ReleaseClosedClaims(scope DelistScope) error
}

// ProofStore 持久化加密后的付款凭证。
type ProofStore interface {
	ProofByID(id uint) (*supplydomain.PaymentProof, error)
	// OwnedProofIDs 返回 ids 中属于该供应商的凭证。
	OwnedProofIDs(supplierID uint, ids []uint) ([]uint, error)
	// UsedProofIDs 返回 ids 中已被成品号引用的凭证。
	UsedProofIDs(ids []uint) ([]uint, error)
	CreateProof(proof *supplydomain.PaymentProof) error
	CountUnusedProofs(supplierID uint) (int64, error)
	DeleteUnusedProofs(supplierID uint, before time.Time) error
}

// AccessLogStore 追加查看凭据的记录。
type AccessLogStore interface {
	CreateAccessLog(log *supplydomain.CredentialAccessLog) error
	ListAccessLogs(filter AccessLogFilter) ([]supplydomain.CredentialAccessLog, int64, error)
}

// Store 汇总本模块的持久化端口；事务内必须只用闭包收到的 Store。
type Store interface {
	AccountTypeStore
	SupplierStore
	SpecStore
	BatchStore
	ItemStore
	ProofStore
	AccessLogStore
	WithinTransaction(fn func(tx Store) error) error
}

// ProductReader 读取可供货规格对应的商品。
type ProductReader interface {
	ListByIDs(ids []uint) ([]productdomain.Product, error)
}

// SKUReader 读取可供货规格对应的 SKU。
type SKUReader interface {
	ListByIDs(ids []uint) ([]productdomain.ProductSKU, error)
}

// UserReader 读取供应商绑定的前台用户。
type UserReader interface {
	GetByEmail(email string) (*userdomain.User, error)
	ListByIDs(ids []uint) ([]userdomain.User, error)
}
