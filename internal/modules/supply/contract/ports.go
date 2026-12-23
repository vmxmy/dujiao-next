package contract

import (
	"time"

	cardsecretcontract "github.com/dujiao-next/internal/modules/cardsecret/contract"
	cardsecretdomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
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
	SaleStatus      string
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

// DelistScope 指定下架的范围，三者必须恰好填写一个。
type DelistScope struct {
	SupplierID uint
	BatchID    uint
	ItemID     uint
}

// Delisting 记录谁在何时因为什么原因下架；AdminID 为 0 表示系统下架。
type Delisting struct {
	AdminID uint
	Reason  string
	At      time.Time
}

// DelistResult 是一次下架的结果：Pending 是仍被订单占用、记为待下架的数量。
type DelistResult struct {
	Delisted int `json:"delisted"`
	Pending  int `json:"pending"`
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
	// LockSupplier 与 LockActiveSupplier 相同，但不要求启用。上架与下架都先占住供应商行，彼此互斥。
	LockSupplier(id uint) error
}

// SpecStore 持久化可供货规格。
type SpecStore interface {
	SpecByID(id uint) (*supplydomain.Spec, error)
	ListSpecs(enabledOnly bool) ([]supplydomain.Spec, error)
	// CreateSpec 在 SKU 已开放供货时返回 ErrSpecExists。
	CreateSpec(spec *supplydomain.Spec) error
	UpdateSpec(id uint, accountTypeCode string, enabled bool, delistDays int) error
	SpecBySKU(skuID uint) (*supplydomain.Spec, error)
	// LockSKU 在事务内占住 SKU 行，使开放供货、上架与普通卡密入库互斥；SKU 不存在时返回 false。
	LockSKU(skuID uint) (bool, error)
	// IsSupplySKU 判断 SKU 是否由供货独占：正在接受供货，或还有未售出的成品号。独占的 SKU 不能放入普通卡密。
	IsSupplySKU(skuID uint) (bool, error)
	// AccountSKUIDs 返回 skuIDs 中按成品号销售的 SKU。独占规则生效前遗留了普通卡密的 SKU，在卖完之前仍按普通卡密销售。
	AccountSKUIDs(skuIDs []uint) ([]uint, error)
	ListAccountSKUIDs() ([]uint, error)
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
	// UnsoldItems 返回范围内待审核与已通过的成品号，不含密文；是否已售由调用方按卡密行判断。
	UnsoldItems(scope DelistScope) ([]supplydomain.Item, error)
	// CloseItems 把成品号置为已下架并释放占用。
	CloseItems(ids []uint, delisting Delisting) error
	// MarkDelisting 记录仍被订单占用的成品号的下架原因，状态保持已通过。
	MarkDelisting(ids []uint, delisting Delisting) error
	// ListedItemsBySKU 返回 SKU 下已上架的成品号，不含密文。
	ListedItemsBySKU(skuID uint) ([]supplydomain.Item, error)
	// UnlistedItems 返回已通过但没有上架的成品号，不含密文。
	UnlistedItems(afterID uint, limit int) ([]supplydomain.Item, error)
	// WithdrawnCardSecretIDs 返回卡密行已撤下、成品号仍为已通过的关联。
	WithdrawnCardSecretIDs(limit int) ([]uint, error)
	// PurgeableItems 返回关闭时间不晚于 before、从未售出且尚未清除的成品号，不含密文。
	PurgeableItems(before time.Time, limit int) ([]supplydomain.Item, error)
	// PurgeItem 清除一个已关闭成品号的凭据密文与付款凭证；状态已变化时返回 false。
	PurgeItem(item supplydomain.Item, at time.Time) (bool, error)
	// ExistingClaims 返回已被占用的键。
	ExistingClaims(claims []supplydomain.Claim) ([]supplydomain.Claim, error)
	// CreateClaims 在任意一条撞上唯一约束时返回 ErrDuplicate。
	CreateClaims(claims []supplydomain.Claim) error
	ReleaseItemClaims(itemID uint) error
}

// OrderItemStore 是订单事务内需要的成品号端口，实现必须绑定到同一事务。
type OrderItemStore interface {
	DeliveryStore
	// ItemsByCardSecretIDs 返回关联这些卡密行的成品号，含密文。
	ItemsByCardSecretIDs(cardSecretIDs []uint) ([]supplydomain.Item, error)
	// CloseWithdrawn 关闭卡密行已撤下的成品号并释放占用。
	CloseWithdrawn(cardSecretIDs []uint, at time.Time) error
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
	OrderItemStore
	AfterSaleStore
	SettlementStore
	// CardSecrets 返回绑定到同一事务的卡密库存端口。
	CardSecrets() cardsecretcontract.AccountStock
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

// CardStateReader 读取卡密行（含软删除）的当前状态，用来推导售卖状态。
type CardStateReader interface {
	ListByIDsWithDeleted(ids []uint) ([]cardsecretdomain.Secret, error)
}

// RestockChecker 判断 SKU 是否绑定了卡台补货。
type RestockChecker interface {
	HasRestockBinding(productID, skuID uint) (bool, error)
}

// AlertNotifier 把凭据无法读取与交付被扣住的告警投递给管理员。
type AlertNotifier interface {
	NotifyCredentialsUnavailable(cardSecretIDs []uint) error
	// NotifyDeliveryHeld 告知有已付款订单因违规号无货可换而没有交付。
	NotifyDeliveryHeld(orderNo string) error
}
