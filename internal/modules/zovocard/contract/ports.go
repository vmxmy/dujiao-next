package contract

import (
	"time"

	cardsecretcontract "github.com/dujiao-next/internal/modules/cardsecret/contract"
	cardsecretdomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	zovocarddomain "github.com/dujiao-next/internal/modules/zovocard/domain"
)

// ConfigRepository 持久化唯一的一行接入配置；没有配置时返回 nil, nil。
type ConfigRepository interface {
	Get() (*zovocarddomain.Config, error)
	Save(config *zovocarddomain.Config) error
}

// BindingRepository 持久化 SKU 与卡台套餐的绑定。
type BindingRepository interface {
	GetByID(id uint) (*zovocarddomain.Binding, error)
	GetBySKU(productID, skuID uint) (*zovocarddomain.Binding, error)
	List(page, pageSize int) ([]zovocarddomain.Binding, int64, error)
	ListAutoReplenish() ([]zovocarddomain.Binding, error)
	Create(binding *zovocarddomain.Binding) error
	Update(binding *zovocarddomain.Binding) error
	Delete(id uint) error
}

// JobFilter 是导入任务列表查询条件。
type JobFilter struct {
	BindingID uint
	Page      int
	PageSize  int
}

// JobRepository 持久化导入任务。
type JobRepository interface {
	GetByID(id uint) (*zovocarddomain.Job, error)
	Create(job *zovocarddomain.Job) error
	Update(job *zovocarddomain.Job) error
	List(filter JobFilter) ([]zovocarddomain.Job, int64, error)
	FindOpenByBinding(bindingID uint) (*zovocarddomain.Job, error)
	LatestAutoByBinding(bindingID uint) (*zovocarddomain.Job, error)
	SumIssueRequestedSince(bindingID uint, since time.Time) (int, error)
	// SumIssueRequestedByPlanSince 按套餐统计 since 之后创建、可能已扣费的发码张数（失败任务不计）。
	SumIssueRequestedByPlanSince(since time.Time) (map[string]int, error)
}

// ImportedCDKRepository 记录已入库的卡台 CDK。
type ImportedCDKRepository interface {
	ListByProviderIDs(ids []int64) ([]zovocarddomain.ImportedCDK, error)
	CreateBatch(items []zovocarddomain.ImportedCDK) error
	// Relink 把已有导入记录改连到新写入的卡密：按 ProviderCDKID 覆盖归属与卡密关联，并清除失效标记。
	Relink(items []zovocarddomain.ImportedCDK) error
	ListByCardSecretIDs(ids []uint) ([]zovocarddomain.ImportedCDK, error)
	// MarkDead 记录卡台报告的失效状态；只应在事务句柄上调用。对账与下架同一事务；管理员停用要等卡台答复，在下架之后另开事务。
	MarkDead(marks []DeadMark, at time.Time) error
	// ListDead 按 dead_at 倒序列出失效码；after 非空时只返回 dead_at 晚于它的记录，limit 不大于 0 时不限条数。
	ListDead(after *time.Time, limit int) ([]zovocarddomain.ImportedCDK, error)
}

// DeadMark 是对一条导入记录的失效标记；Withdrawn 为 false 表示卡密已被订单占用。
type DeadMark struct {
	ProviderCDKID int64
	Status        string
	Withdrawn     bool
}

// ReconcileStateRepository 持久化唯一一行对账状态；从未对账时 Get 返回 nil, nil。
type ReconcileStateRepository interface {
	Get() (*zovocarddomain.ReconcileState, error)
	Save(state *zovocarddomain.ReconcileState) error
}

// SecretStateReader 读取卡密行（含软删除）的当前状态，用来判断导入记录所连卡密的去向。
type SecretStateReader interface {
	ListByIDsWithDeleted(ids []uint) ([]cardsecretdomain.Secret, error)
}

type HeldStockReader interface {
	ListAvailableBySource(source string, afterID uint, limit int) ([]cardsecretdomain.Secret, error)
}

// Alert 是发给管理员的一条对账告警；文案由适配器按语言生成。
type Alert struct {
	Kind  string // zovocarddomain.Alert*
	Dead  []zovocarddomain.ImportedCDK
	State zovocarddomain.ReconcileState
}

// AlertNotifier 把对账告警投递给管理员；返回错误表示没有送出，调用方稍后重发。
type AlertNotifier interface {
	Notify(alert Alert) error
}

// TransactionRepositories 是导入写入阶段在同一事务内可用的端口。
type TransactionRepositories struct {
	Jobs              JobRepository
	ImportedCDKs      ImportedCDKRepository
	CardSecrets       cardsecretcontract.Repository
	CardSecretBatches cardsecretcontract.BatchRepository
}

// UnitOfWork 把卡密库存、批次与导入记录绑定到同一事务。
type UnitOfWork interface {
	WithinTransaction(fn func(repositories TransactionRepositories) error) error
}

// ProductReader 读取绑定目标商品。
type ProductReader interface {
	GetByID(id string) (*productdomain.Product, error)
}

// SKUReader 读取绑定目标 SKU。
type SKUReader interface {
	GetByID(id uint) (*productdomain.ProductSKU, error)
}

// SupplySKUReader 判断 SKU 是否由供货独占；独占的 SKU 不能由卡台补货。
type SupplySKUReader interface {
	IsSupplySKU(skuID uint) (bool, error)
}

// InventoryCounter 统计 SKU 可用卡密数量。
type InventoryCounter interface {
	CountAvailable(productID, skuID uint) (int64, error)
}
