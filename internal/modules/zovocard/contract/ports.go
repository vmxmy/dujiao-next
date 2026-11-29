package contract

import (
	"time"

	cardsecretcontract "github.com/dujiao-next/internal/modules/cardsecret/contract"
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
}

// ImportedCDKRepository 记录已入库的卡台 CDK。
type ImportedCDKRepository interface {
	ExistingProviderIDs(ids []int64) (map[int64]bool, error)
	CreateBatch(items []zovocarddomain.ImportedCDK) error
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

// InventoryCounter 统计 SKU 可用卡密数量。
type InventoryCounter interface {
	CountAvailable(productID, skuID uint) (int64, error)
}
