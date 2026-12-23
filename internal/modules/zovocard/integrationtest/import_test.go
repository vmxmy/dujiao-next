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
	issueErrs     []error
	issueKeys     []string
	issueRequests []zovocardcontract.IssueRequest
	issuedByKey   map[string][]zovocardcontract.CDK
	nextID        int64

	// cdks 是卡台上的全部码；ListCDKs 与 FindCDK 都读它。
	cdks []zovocardcontract.CDK
	// unlisted 的码不出现在清单里，但按 ID 仍查得到（模拟翻页漏读）。
	unlisted map[int64]bool
	// hideAll 模拟换了 API Key：清单为空，按 ID 也查不到。
	hideAll bool
	// scanFault 在对账扫描时改写一页清单结果。
	scanFault func(page int, items []zovocardcontract.CDK, total int) ([]zovocardcontract.CDK, int, error)
	onFind    func(id int64)
	findCalls []int64
	findErr   error

	// disableCalls 记录每次停用调用收到的 ID。
	disableCalls [][]int64
	// disableErr 非空时停用调用直接返回它。
	disableErr error
	// disableOnly 非空时卡台只确认其中的 ID。
	disableOnly map[int64]bool

	spendable string
	plans     []zovocardcontract.Plan
}

func (f *fakeProvider) ListPlans(context.Context, zovocardcontract.Credentials) (*zovocardcontract.PlanCatalog, error) {
	return &zovocardcontract.PlanCatalog{Plans: f.plans}, nil
}

func (f *fakeProvider) GetBalance(context.Context, zovocardcontract.Credentials) (*zovocardcontract.Balance, error) {
	return &zovocardcontract.Balance{Balance: f.spendable, SpendableBalance: f.spendable}, nil
}

func (f *fakeProvider) ListCDKs(_ context.Context, _ zovocardcontract.Credentials, query zovocardcontract.ListCDKsQuery) (*zovocardcontract.CDKPage, error) {
	matching := make([]zovocardcontract.CDK, 0, len(f.cdks))
	for _, cdk := range f.cdks {
		if f.hideAll || f.unlisted[cdk.ID] || (query.Status != "" && cdk.Status != query.Status) || (query.Plan != "" && cdk.Plan != query.Plan) {
			continue
		}
		matching = append(matching, cdk)
	}
	start := min((query.Page-1)*query.PageSize, len(matching))
	items := matching[start:min(start+query.PageSize, len(matching))]
	total := len(matching)
	if f.scanFault != nil {
		var err error
		if items, total, err = f.scanFault(query.Page, items, total); err != nil {
			return nil, err
		}
	}
	return &zovocardcontract.CDKPage{Items: items, Total: total}, nil
}

func (f *fakeProvider) FindCDK(_ context.Context, _ zovocardcontract.Credentials, id int64) (*zovocardcontract.CDK, error) {
	f.findCalls = append(f.findCalls, id)
	if f.onFind != nil {
		f.onFind(id)
	}
	if f.findErr != nil {
		return nil, f.findErr
	}
	if f.hideAll {
		return nil, nil
	}
	for _, cdk := range f.cdks {
		if cdk.ID == id {
			return &cdk, nil
		}
	}
	return nil, nil
}

// IssueCDKs 模拟卡台幂等：同一个键总是返回同一批码。
func (f *fakeProvider) IssueCDKs(_ context.Context, _ zovocardcontract.Credentials, request zovocardcontract.IssueRequest, key string) ([]zovocardcontract.CDK, error) {
	f.issueKeys = append(f.issueKeys, key)
	f.issueRequests = append(f.issueRequests, request)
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
		issued = append(issued, zovocardcontract.CDK{ID: id, Code: fmt.Sprintf("ZC-%d-FULLCODE", id), Plan: request.Plan, Status: "unused", FeeMinor: 15})
	}
	f.issuedByKey[key] = issued
	f.cdks = append(f.cdks, issued...)
	return issued, nil
}

type fakeNotifier struct {
	alerts   []zovocardcontract.Alert
	failNext int
}

func (n *fakeNotifier) Notify(alert zovocardcontract.Alert) error {
	if n.failNext > 0 {
		n.failNext--
		return errors.New("send failed")
	}
	n.alerts = append(n.alerts, alert)
	return nil
}

func (n *fakeNotifier) kinds() []string {
	kinds := make([]string, 0, len(n.alerts))
	for _, alert := range n.alerts {
		kinds = append(kinds, alert.Kind)
	}
	return kinds
}

type fixture struct {
	db       *gorm.DB
	service  *zovocardapp.Service
	provider *fakeProvider
	notifier *fakeNotifier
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
		&zovocarddomain.Config{}, &zovocarddomain.Binding{}, &zovocarddomain.Job{}, &zovocarddomain.ImportedCDK{}, &zovocarddomain.ReconcileState{},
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

	provider := &fakeProvider{
		issuedByKey: map[string][]zovocardcontract.CDK{},
		spendable:   "1000.00",
		plans: []zovocardcontract.Plan{
			{Key: "plus", Enabled: true, ServiceFeeUSDMinor: 15, CheckoutCurrency: "PHP", CheckoutAmountMinor: 98214},
			{Key: "go", Enabled: true, ServiceFeeUSDMinor: 15, CheckoutCurrency: "PHP", CheckoutAmountMinor: 30000},
		},
	}
	notifier := &fakeNotifier{}
	service, err := zovocardbootstrap.New(zovocardbootstrap.Dependencies{
		Configs:           zovocardgormstore.NewConfigStore(db),
		Bindings:          zovocardgormstore.NewBindingStore(db),
		Jobs:              zovocardgormstore.NewJobStore(db),
		ImportedCDKs:      zovocardgormstore.NewImportedCDKStore(db),
		CardSecrets:       cardsecretgormstore.New(db),
		CardSecretBatches: cardsecretgormstore.NewBatch(db),
		Products:          productgormstore.NewProductStore(db),
		SKUs:              productgormstore.NewSKUStore(db),
		SupplySKUs:        noSupplySKUs{},
		Provider:          provider,
		AppSecretKey:      "test-secret",
		ReconcileStates:   zovocardgormstore.NewReconcileStateStore(db),
		Notifier:          notifier,
	})
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	if _, err := service.SaveConfig(zovocardapp.SaveConfigInput{APIKey: "sk_test_0123456789", CheckoutCurrency: "PHP", CheckoutMinorPerU: 5820}); err != nil {
		t.Fatalf("save config: %v", err)
	}
	binding.ProductID = product.ID
	binding.SKUID = sku.ID
	created, err := service.CreateBinding(binding)
	if err != nil {
		t.Fatalf("create binding: %v", err)
	}
	return &fixture{db: db, service: service, provider: provider, notifier: notifier, binding: created}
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
	var records []zovocarddomain.ImportedCDK
	if err := f.db.Find(&records).Error; err != nil || len(records) != 3 {
		t.Fatalf("imported records = %d err=%v, want 3", len(records), err)
	}
	for _, record := range records {
		var secret cardsecretdomain.Secret
		if err := f.db.First(&secret, record.CardSecretID).Error; err != nil || secret.Secret != fmt.Sprintf("ZC-%d-FULLCODE", record.ProviderCDKID) {
			t.Fatalf("record %d must link to its own card secret, got id=%d secret=%q err=%v", record.ProviderCDKID, record.CardSecretID, secret.Secret, err)
		}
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
	f.provider.cdks = []zovocardcontract.CDK{
		{ID: 1, Code: "ZC-1-FULLCODE", Plan: "plus", Status: "unused", FeeMinor: 15},
		{ID: 2, Code: "", Plan: "plus", Status: "unused"},
		{ID: 3, Code: "ZC-3-FULLCODE", Plan: "plus", Status: "unused", FeeMinor: 15},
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
	f.reconcile(t)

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

func (f *fixture) deleteSecretsOf(t *testing.T, providerIDs ...int64) {
	t.Helper()
	ids := make([]uint, 0, len(providerIDs))
	for _, id := range providerIDs {
		ids = append(ids, f.imported(t, id).CardSecretID)
	}
	deleted, err := cardsecretgormstore.New(f.db).BatchDeleteByIDs(ids)
	if err != nil || deleted != int64(len(ids)) {
		t.Fatalf("delete secrets of %v: deleted=%d err=%v", providerIDs, deleted, err)
	}
}

func (f *fixture) syncAll(t *testing.T) *zovocarddomain.Job {
	t.Helper()
	job, err := f.service.SyncExisting(context.Background(), zovocardapp.SyncInput{BindingID: f.binding.ID, Limit: 10})
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	return job
}

func TestSyncReimportsCodesDeletedBeforeSale(t *testing.T) {
	f := newFixture(t, zovocardapp.BindingInput{Plan: "plus"})
	f.addUnused(1, 2, 3)
	if job := f.syncAll(t); job.Imported != 3 {
		t.Fatalf("first sync imported = %d, want 3", job.Imported)
	}
	oldSecretIDs := map[int64]uint{1: f.imported(t, 1).CardSecretID, 2: f.imported(t, 2).CardSecretID}
	f.deleteSecretsOf(t, 1, 2)

	job := f.syncAll(t)

	if job.Imported != 2 || job.CardSecretBatchID == nil {
		t.Fatalf("second sync: want 2 imported into a new batch, got %+v", job)
	}
	if got := f.availableSecrets(t); got != 3 {
		t.Fatalf("available secrets = %d, want 3", got)
	}
	var rows int64
	if err := f.db.Model(&zovocarddomain.ImportedCDK{}).Count(&rows).Error; err != nil || rows != 3 {
		t.Fatalf("imported rows = %d err=%v, want 3", rows, err)
	}
	for id, oldID := range oldSecretIDs {
		record := f.imported(t, id)
		secret := f.secretOf(t, id)
		if record.CardSecretID == oldID || secret.DeletedAt != nil || secret.Status != cardsecretdomain.StatusAvailable ||
			secret.Secret != fmt.Sprintf("ZC-%d-FULLCODE", id) {
			t.Fatalf("cdk %d must relink to a new live secret: record=%+v secret=%+v", id, record, secret)
		}
		if record.JobID != job.ID || record.CardSecretBatchID != *job.CardSecretBatchID || record.DeadStatus != "" || record.DeadAt != nil || record.Withdrawn {
			t.Fatalf("cdk %d relink must refresh job, batch and reset dead marks: %+v", id, record)
		}
	}
}

func TestSyncStillBlocksSoldCodes(t *testing.T) {
	f := newFixture(t, zovocardapp.BindingInput{Plan: "plus"})
	f.addUnused(1)
	f.syncAll(t)
	if used, err := cardsecretgormstore.New(f.db).MarkUsed([]uint{f.imported(t, 1).CardSecretID}, 55, time.Now()); err != nil || used != 1 {
		t.Fatalf("mark used: used=%d err=%v", used, err)
	}
	f.deleteSecretsOf(t, 1)

	if job := f.syncAll(t); job.Imported != 0 {
		t.Fatalf("sold code must stay blocked, imported = %d", job.Imported)
	}
	if got := f.availableSecrets(t); got != 0 {
		t.Fatalf("available secrets = %d, want 0", got)
	}
}

// DisableCDKs 把仍是 unused 的码改成 disabled，并返回这些码的 ID。
func (f *fakeProvider) DisableCDKs(_ context.Context, _ zovocardcontract.Credentials, ids []int64) ([]int64, error) {
	f.disableCalls = append(f.disableCalls, append([]int64(nil), ids...))
	if f.disableErr != nil {
		return nil, f.disableErr
	}
	disabled := make([]int64, 0, len(ids))
	for _, id := range ids {
		if f.disableOnly != nil && !f.disableOnly[id] {
			continue
		}
		for i := range f.cdks {
			if f.cdks[i].ID == id && f.cdks[i].Status == "unused" {
				f.cdks[i].Status = "disabled"
				disabled = append(disabled, id)
			}
		}
	}
	return disabled, nil
}

type noSupplySKUs struct{}

func (noSupplySKUs) IsSupplySKU(uint) (bool, error) { return false, nil }
