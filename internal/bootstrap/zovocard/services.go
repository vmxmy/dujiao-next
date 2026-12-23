package zovocardbootstrap

import (
	"errors"

	cardsecretcontract "github.com/dujiao-next/internal/modules/cardsecret/contract"
	zovocardapp "github.com/dujiao-next/internal/modules/zovocard/application"
	zovocardcontract "github.com/dujiao-next/internal/modules/zovocard/contract"

	"gorm.io/gorm"
)

// JobStore 是导入任务持久化与事务入口。
type JobStore interface {
	zovocardcontract.JobRepository
	Transaction(fn func(tx *gorm.DB) error) error
	BindTx(tx *gorm.DB) zovocardcontract.JobRepository
}

// ImportedCDKStore 是导入记录持久化与事务绑定能力。
type ImportedCDKStore interface {
	zovocardcontract.ImportedCDKRepository
	BindTx(tx *gorm.DB) zovocardcontract.ImportedCDKRepository
}

// CardSecretStore 是卡密库存端口与事务绑定能力。
type CardSecretStore interface {
	cardsecretcontract.Repository
	BindTx(tx *gorm.DB) cardsecretcontract.Repository
}

// CardSecretBatchStore 是卡密批次端口与事务绑定能力。
type CardSecretBatchStore interface {
	cardsecretcontract.BatchRepository
	BindTx(tx *gorm.DB) cardsecretcontract.BatchRepository
}

// Dependencies 是卡台导入服务的装配依赖。
type Dependencies struct {
	Configs           zovocardcontract.ConfigRepository
	Bindings          zovocardcontract.BindingRepository
	Jobs              JobStore
	ImportedCDKs      ImportedCDKStore
	CardSecrets       CardSecretStore
	CardSecretBatches CardSecretBatchStore
	Products          zovocardcontract.ProductReader
	SKUs              zovocardcontract.SKUReader
	SupplySKUs        zovocardcontract.SupplySKUReader
	Provider          zovocardcontract.Provider
	AppSecretKey      string
	ReconcileStates   zovocardcontract.ReconcileStateRepository
	Notifier          zovocardcontract.AlertNotifier
}

// New 装配卡台导入服务，并把卡密写入与导入记录绑定到同一事务。
func New(deps Dependencies) (*zovocardapp.Service, error) {
	if deps.Configs == nil || deps.Bindings == nil || deps.Jobs == nil || deps.ImportedCDKs == nil ||
		deps.CardSecrets == nil || deps.CardSecretBatches == nil || deps.Products == nil || deps.SKUs == nil ||
		deps.SupplySKUs == nil || deps.Provider == nil || deps.ReconcileStates == nil {
		return nil, errors.New("zovocard bootstrap: missing dependency")
	}
	return zovocardapp.NewService(zovocardapp.Dependencies{
		Configs:      deps.Configs,
		Bindings:     deps.Bindings,
		Jobs:         deps.Jobs,
		ImportedCDKs: deps.ImportedCDKs,
		Transactions: &unitOfWork{
			jobs:              deps.Jobs,
			importedCDKs:      deps.ImportedCDKs,
			cardSecrets:       deps.CardSecrets,
			cardSecretBatches: deps.CardSecretBatches,
		},
		Products:     deps.Products,
		SKUs:         deps.SKUs,
		SupplySKUs:   deps.SupplySKUs,
		Inventory:    deps.CardSecrets,
		Provider:     deps.Provider,
		AppSecretKey: deps.AppSecretKey,

		ReconcileStates: deps.ReconcileStates,
		HeldStock:       deps.CardSecrets,
		Secrets:         deps.CardSecrets,
		Notifier:        deps.Notifier,
	}), nil
}

type unitOfWork struct {
	jobs              JobStore
	importedCDKs      ImportedCDKStore
	cardSecrets       CardSecretStore
	cardSecretBatches CardSecretBatchStore
}

func (u *unitOfWork) WithinTransaction(fn func(repositories zovocardcontract.TransactionRepositories) error) error {
	return u.jobs.Transaction(func(tx *gorm.DB) error {
		return fn(zovocardcontract.TransactionRepositories{
			Jobs:              u.jobs.BindTx(tx),
			ImportedCDKs:      u.importedCDKs.BindTx(tx),
			CardSecrets:       u.cardSecrets.BindTx(tx),
			CardSecretBatches: u.cardSecretBatches.BindTx(tx),
		})
	})
}
