package integrationtest

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	zovocardbootstrap "github.com/dujiao-next/internal/bootstrap/zovocard"
	"github.com/dujiao-next/internal/constants"
	cardsecretdomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
	cardsecretgormstore "github.com/dujiao-next/internal/modules/cardsecret/infrastructure/gormstore"
	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	productgormstore "github.com/dujiao-next/internal/modules/catalog/product/store/gormstore"
	zovocardapp "github.com/dujiao-next/internal/modules/zovocard/application"
	zovocardcontract "github.com/dujiao-next/internal/modules/zovocard/contract"
	zovocarddomain "github.com/dujiao-next/internal/modules/zovocard/domain"
	zovocardgormstore "github.com/dujiao-next/internal/modules/zovocard/infrastructure/gormstore"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"

	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

type fakeProvider struct {
	issueErrs   []error
	issueKeys   []string
	issuedByKey map[string][]zovocardcontract.CDK
	nextID      int64
	unused      []zovocardcontract.CDK
}

func (f *fakeProvider) ListPlans(context.Context, zovocardcontract.Credentials) (*zovocardcontract.PlanCatalog, error) {
	return &zovocardcontract.PlanCatalog{}, nil
}

func (f *fakeProvider) GetBalance(context.Context, zovocardcontract.Credentials) (*zovocardcontract.Balance, error) {
	return &zovocardcontract.Balance{}, nil
}

func (f *fakeProvider) ListCDKs(_ context.Context, _ zovocardcontract.Credentials, query zovocardcontract.ListCDKsQuery) (*zovocardcontract.CDKPage, error) {
	start := (query.Page - 1) * query.PageSize
	if start >= len(f.unused) {
		return &zovocardcontract.CDKPage{Total: len(f.unused)}, nil
	}
	end := min(start+query.PageSize, len(f.unused))
	return &zovocardcontract.CDKPage{Items: f.unused[start:end], Total: len(f.unused)}, nil
}

// IssueCDKs 模拟卡台幂等：同一个键总是返回同一批码。
func (f *fakeProvider) IssueCDKs(_ context.Context, _ zovocardcontract.Credentials, request zovocardcontract.IssueRequest, key string) ([]zovocardcontract.CDK, error) {
	f.issueKeys = append(f.issueKeys, key)
	if len(f.issueErrs) > 0 {
		err := f.issueErrs[0]
		f.issueErrs = f.issueErrs[1:]
		return nil, err
	}
	if previous, ok := f.issuedByKey[key]; ok {
		return previous, nil
	}
	issued := make([]zovocardcontract.CDK, 0, request.Count)
	for range request.Count {
		f.nextID++
		id := 1000 + f.nextID
		issued = append(issued, zovocardcontract.CDK{ID: id, Code: fmt.Sprintf("ZC-%d-FULLCODE", id), Plan: request.Plan, FeeMinor: 15})
	}
	f.issuedByKey[key] = issued
	return issued, nil
}

type fixture struct {
	db       *gorm.DB
	service  *zovocardapp.Service
	provider *fakeProvider
	binding  *zovocarddomain.Binding
}

func newFixture(t *testing.T, binding zovocardapp.BindingInput) *fixture {
	t.Helper()
	dsn := fmt.Sprintf("file:zovocard_test_%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{DisableForeignKeyConstraintWhenMigrating: true})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&productdomain.Product{}, &productdomain.ProductSKU{},
		&cardsecretdomain.Batch{}, &cardsecretdomain.Secret{},
		&zovocarddomain.Config{}, &zovocarddomain.Binding{}, &zovocarddomain.Job{}, &zovocarddomain.ImportedCDK{},
	); err != nil {
		t.Fatalf("auto migrate: %v", err)
	}
	product := &productdomain.Product{
		CategoryID:      1,
		Slug:            "gpt-plus-cdk",
		TitleJSON:       jsonmap.JSON{"zh-CN": "Plus CDK"},
		PriceAmount:     money.FromDecimal(decimal.NewFromInt(20)),
		PurchaseType:    constants.ProductPurchaseMember,
		FulfillmentType: constants.FulfillmentTypeAuto,
		IsActive:        true,
	}
	if err := db.Create(product).Error; err != nil {
		t.Fatalf("create product: %v", err)
	}
	sku := &productdomain.ProductSKU{ProductID: product.ID, SKUCode: productdomain.DefaultSKUCode, PriceAmount: product.PriceAmount, IsActive: true}
	if err := db.Create(sku).Error; err != nil {
		t.Fatalf("create sku: %v", err)
	}

	provider := &fakeProvider{issuedByKey: map[string][]zovocardcontract.CDK{}}
	service, err := zovocardbootstrap.New(zovocardbootstrap.Dependencies{
		Configs:           zovocardgormstore.NewConfigStore(db),
		Bindings:          zovocardgormstore.NewBindingStore(db),
		Jobs:              zovocardgormstore.NewJobStore(db),
		ImportedCDKs:      zovocardgormstore.NewImportedCDKStore(db),
		CardSecrets:       cardsecretgormstore.New(db),
		CardSecretBatches: cardsecretgormstore.NewBatch(db),
		Products:          productgormstore.NewProductStore(db),
		SKUs:              productgormstore.NewSKUStore(db),
		Provider:          provider,
		AppSecretKey:      "test-secret",
	})
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	if _, err := service.SaveConfig(zovocardapp.SaveConfigInput{APIKey: "sk_test_0123456789"}); err != nil {
		t.Fatalf("save config: %v", err)
	}
	binding.ProductID = product.ID
	binding.SKUID = sku.ID
	created, err := service.CreateBinding(binding)
	if err != nil {
		t.Fatalf("create binding: %v", err)
	}
	return &fixture{db: db, service: service, provider: provider, binding: created}
}

func (f *fixture) availableSecrets(t *testing.T) int64 {
	t.Helper()
	count, err := cardsecretgormstore.New(f.db).CountAvailable(f.binding.ProductID, f.binding.SKUID)
	if err != nil {
		t.Fatalf("count available: %v", err)
	}
	return count
}

func TestIssueNewImportsCodesIntoCardSecretStock(t *testing.T) {
	f := newFixture(t, zovocardapp.BindingInput{Plan: "plus"})

	job, err := f.service.IssueNew(context.Background(), zovocardapp.IssueInput{BindingID: f.binding.ID, Count: 3, AdminID: 7})
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if job.Status != zovocarddomain.JobStatusSucceeded || job.Imported != 3 || job.FeeMinor != 45 || job.CardSecretBatchID == nil {
		t.Fatalf("unexpected job: %+v", job)
	}
	if got := f.availableSecrets(t); got != 3 {
		t.Fatalf("available secrets = %d, want 3", got)
	}
	var batch cardsecretdomain.Batch
	if err := f.db.First(&batch, *job.CardSecretBatchID).Error; err != nil || batch.Source != constants.CardSecretSourceZovoCard || batch.TotalCount != 3 {
		t.Fatalf("unexpected batch %+v err=%v", batch, err)
	}
}

func TestUncertainIssueRetriesWithSameKeyAndImportsOnce(t *testing.T) {
	f := newFixture(t, zovocardapp.BindingInput{Plan: "plus"})
	f.provider.issueErrs = []error{&zovocardcontract.ProviderError{Message: "request timeout", Uncertain: true}}

	job, err := f.service.IssueNew(context.Background(), zovocardapp.IssueInput{BindingID: f.binding.ID, Count: 2})
	if !errors.Is(err, zovocardcontract.ErrProviderUncertain) || job.Status != zovocarddomain.JobStatusUncertain {
		t.Fatalf("want uncertain job, got job=%+v err=%v", job, err)
	}
	if _, err := f.service.IssueNew(context.Background(), zovocardapp.IssueInput{BindingID: f.binding.ID, Count: 2}); !errors.Is(err, zovocardcontract.ErrJobInProgress) {
		t.Fatalf("new issue while uncertain: err=%v, want ErrJobInProgress", err)
	}

	retried, err := f.service.RetryJob(context.Background(), job.ID)
	if err != nil || retried.Status != zovocarddomain.JobStatusSucceeded || retried.Imported != 2 {
		t.Fatalf("retry: job=%+v err=%v", retried, err)
	}
	if len(f.provider.issueKeys) != 2 || f.provider.issueKeys[0] != f.provider.issueKeys[1] {
		t.Fatalf("retry must reuse the idempotency key, got %v", f.provider.issueKeys)
	}
	if _, err := f.service.RetryJob(context.Background(), job.ID); !errors.Is(err, zovocardcontract.ErrJobNotRetryable) {
		t.Fatalf("second retry: err=%v, want ErrJobNotRetryable", err)
	}
	if got := f.availableSecrets(t); got != 2 {
		t.Fatalf("available secrets = %d, want 2", got)
	}
}

func TestRejectedIssueFailsWithoutStock(t *testing.T) {
	f := newFixture(t, zovocardapp.BindingInput{Plan: "plus"})
	f.provider.issueErrs = []error{&zovocardcontract.ProviderError{HTTPStatus: 400, Message: "insufficient balance"}}

	job, err := f.service.IssueNew(context.Background(), zovocardapp.IssueInput{BindingID: f.binding.ID, Count: 1})
	if !errors.Is(err, zovocardcontract.ErrProviderRejected) || job.Status != zovocarddomain.JobStatusFailed {
		t.Fatalf("want failed job, got job=%+v err=%v", job, err)
	}
	if got := f.availableSecrets(t); got != 0 {
		t.Fatalf("available secrets = %d, want 0", got)
	}
}

func TestSyncExistingSkipsImportedAndPrefixOnlyCodes(t *testing.T) {
	f := newFixture(t, zovocardapp.BindingInput{Plan: "plus"})
	f.provider.unused = []zovocardcontract.CDK{
		{ID: 1, Code: "ZC-1-FULLCODE", Plan: "plus", FeeMinor: 15},
		{ID: 2, Code: "", Plan: "plus"},
		{ID: 3, Code: "ZC-3-FULLCODE", Plan: "plus", FeeMinor: 15},
	}

	first, err := f.service.SyncExisting(context.Background(), zovocardapp.SyncInput{BindingID: f.binding.ID, Limit: 10})
	if err != nil || first.Imported != 2 || first.Skipped != 1 {
		t.Fatalf("first sync: job=%+v err=%v", first, err)
	}
	second, err := f.service.SyncExisting(context.Background(), zovocardapp.SyncInput{BindingID: f.binding.ID, Limit: 10})
	if err != nil || second.Imported != 0 || second.CardSecretBatchID != nil {
		t.Fatalf("second sync must import nothing: job=%+v err=%v", second, err)
	}
	if got := f.availableSecrets(t); got != 2 {
		t.Fatalf("available secrets = %d, want 2", got)
	}
}

func TestAutoReplenishTopsUpToTargetWithinDailyLimit(t *testing.T) {
	f := newFixture(t, zovocardapp.BindingInput{
		Plan: "plus", AutoReplenish: true, LowStockThreshold: 2, TargetStock: 10, MaxPerRun: 50, DailyLimit: 6,
	})

	f.service.RunAutoReplenish(context.Background())
	if got := f.availableSecrets(t); got != 6 {
		t.Fatalf("after first run available = %d, want 6 (capped by daily limit)", got)
	}
	f.service.RunAutoReplenish(context.Background())
	if got := f.availableSecrets(t); got != 6 {
		t.Fatalf("stock above threshold must not issue, available = %d", got)
	}
	if len(f.provider.issueKeys) != 1 {
		t.Fatalf("issue calls = %d, want 1", len(f.provider.issueKeys))
	}
}
