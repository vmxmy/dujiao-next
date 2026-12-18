package integrationtest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"testing"

	"github.com/dujiao-next/internal/constants"
	cardsecretdomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	zovocardapp "github.com/dujiao-next/internal/modules/zovocard/application"
	zovocardcontract "github.com/dujiao-next/internal/modules/zovocard/contract"
	zovocarddomain "github.com/dujiao-next/internal/modules/zovocard/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"

	"github.com/shopspring/decimal"
)

func (f *fixture) disableStock(count int) (*zovocardapp.DisableResult, error) {
	return f.service.DisableStock(context.Background(), zovocardapp.DisableInput{BindingID: f.binding.ID, Count: count, AdminID: 7})
}

// disabledRequested 是卡台在全部停用调用里收到的 ID，升序。
func (f *fixture) disabledRequested() []int64 {
	ids := make([]int64, 0)
	for _, call := range f.provider.disableCalls {
		ids = append(ids, call...)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// bySecretID 把卡台 CDK ID 按各自卡密 ID 升序排列。
func (f *fixture) bySecretID(t *testing.T, providerIDs ...int64) []int64 {
	t.Helper()
	sorted := append([]int64(nil), providerIDs...)
	sort.Slice(sorted, func(i, j int) bool {
		return f.imported(t, sorted[i]).CardSecretID < f.imported(t, sorted[j]).CardSecretID
	})
	return sorted
}

func (f *fixture) assertDisabledMark(t *testing.T, providerID int64) {
	t.Helper()
	if record := f.imported(t, providerID); record.DeadStatus != "disabled" || !record.Withdrawn || record.DeadAt == nil {
		t.Fatalf("cdk %d must carry the disabled dead mark: %+v", providerID, record)
	}
}

func (f *fixture) assertNoDeadMarks(t *testing.T) {
	t.Helper()
	var records []zovocarddomain.ImportedCDK
	if err := f.db.Find(&records).Error; err != nil {
		t.Fatalf("load imported: %v", err)
	}
	for _, record := range records {
		if record.DeadStatus != "" || record.Withdrawn || record.DeadAt != nil {
			t.Fatalf("cdk %d must not be marked dead: %+v", record.ProviderCDKID, record)
		}
	}
}

func sortedIDs(ids ...int64) []int64 {
	sorted := append([]int64{}, ids...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	return sorted
}

func TestDisableStockWithdrawsNewestHeldThenDisables(t *testing.T) {
	f := newFixture(t, zovocardapp.BindingInput{Plan: "plus"})
	f.importUnused(t, 1, 2, 3, 4)
	order := f.bySecretID(t, 1, 2, 3, 4)
	sold, oldest, picked := order[3], order[0], order[1:3]
	f.sellSecretOf(t, sold)

	result, err := f.disableStock(2)
	if err != nil {
		t.Fatalf("disable: %v", err)
	}

	if result.Requested != 2 || result.Withdrawn != 2 || result.Disabled != 2 || result.Outcome != zovocardapp.DisableOutcomeAnswered {
		t.Fatalf("unexpected result: %+v", result)
	}
	for _, id := range picked {
		if f.secretOf(t, id).DeletedAt == nil {
			t.Fatalf("cdk %d must be withdrawn", id)
		}
		f.assertDisabledMark(t, id)
	}
	if secret := f.secretOf(t, oldest); secret.DeletedAt != nil || secret.Status != cardsecretdomain.StatusAvailable {
		t.Fatalf("oldest held cdk %d must stay on sale: %+v", oldest, secret)
	}
	if secret := f.secretOf(t, sold); secret.DeletedAt != nil || secret.Status != cardsecretdomain.StatusReserved {
		t.Fatalf("sold cdk %d must stay with its order: %+v", sold, secret)
	}
	if got, want := f.disabledRequested(), sortedIDs(picked...); !reflect.DeepEqual(got, want) {
		t.Fatalf("provider asked to disable %v, want %v", got, want)
	}

	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	keys := make([]string, 0, len(decoded))
	for key := range decoded {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	if want := []string{"disabled", "not_disabled_ids", "outcome", "provider_message", "requested", "withdrawn"}; !reflect.DeepEqual(keys, want) {
		t.Fatalf("result keys = %v, want %v", keys, want)
	}
	if !reflect.DeepEqual(decoded["not_disabled_ids"], []any{}) {
		t.Fatalf("not_disabled_ids = %s, want []", raw)
	}
}

func TestDisableStockSkipsCodeReservedAfterSelection(t *testing.T) {
	f := newFixture(t, zovocardapp.BindingInput{Plan: "plus"})
	f.importUnused(t, 1, 2)
	sold := false
	f.provider.onFind = func(int64) {
		if !sold {
			sold = true
			f.sellSecretOf(t, 1)
		}
	}

	result, err := f.disableStock(2)
	if err != nil {
		t.Fatalf("disable: %v", err)
	}

	if result.Withdrawn != 1 {
		t.Fatalf("withdrawn = %d, want 1: %+v", result.Withdrawn, result)
	}
	if secret := f.secretOf(t, 1); secret.DeletedAt != nil {
		t.Fatalf("reserved cdk 1 must not be withdrawn: %+v", secret)
	}
	for _, id := range f.disabledRequested() {
		if id == 1 {
			t.Fatalf("reserved cdk 1 must not be sent to the provider, got %v", f.disabledRequested())
		}
	}
}

func TestDisableStockPartialConfirmLeavesRestReimportable(t *testing.T) {
	f := newFixture(t, zovocardapp.BindingInput{Plan: "plus"})
	f.importUnused(t, 1, 2)
	f.provider.disableOnly = map[int64]bool{2: true}

	result, err := f.disableStock(5)
	if err != nil {
		t.Fatalf("disable: %v", err)
	}

	if result.Requested != 5 || result.Withdrawn != 2 || result.Disabled != 1 || result.Outcome != zovocardapp.DisableOutcomeAnswered {
		t.Fatalf("unexpected result: %+v", result)
	}
	if !reflect.DeepEqual(result.NotDisabledIDs, []int64{1}) {
		t.Fatalf("not disabled = %v, want [1]", result.NotDisabledIDs)
	}
	if f.secretOf(t, 1).DeletedAt == nil {
		t.Fatalf("unconfirmed cdk 1 must stay withdrawn")
	}
	if record := f.imported(t, 1); record.DeadStatus != "" || record.Withdrawn || record.DeadAt != nil {
		t.Fatalf("unconfirmed cdk 1 must not be marked dead: %+v", record)
	}

	f.syncAll(t)

	if secret := f.secretOf(t, 1); secret.DeletedAt != nil || secret.Status != cardsecretdomain.StatusAvailable {
		t.Fatalf("unconfirmed cdk 1 must be back on sale after sync: %+v", secret)
	}
}

func TestDisableStockWithoutUsableAnswer(t *testing.T) {
	tests := []struct {
		name        string
		err         error
		wantOutcome string
		wantMessage string
	}{
		{"rejected", &zovocardcontract.ProviderError{HTTPStatus: 400, Message: "plan disabled"}, zovocardapp.DisableOutcomeRejected, "plan disabled"},
		{"uncertain", &zovocardcontract.ProviderError{Message: "request timeout", Uncertain: true}, zovocardapp.DisableOutcomeUncertain, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, zovocardapp.BindingInput{Plan: "plus"})
			f.importUnused(t, 1, 2)
			f.provider.disableErr = tt.err

			result, err := f.disableStock(2)
			if err != nil {
				t.Fatalf("disable: %v", err)
			}

			if result.Outcome != tt.wantOutcome || result.Withdrawn != 2 || result.Disabled != 0 {
				t.Fatalf("unexpected result: %+v", result)
			}
			if tt.wantMessage != "" && result.ProviderMessage != tt.wantMessage {
				t.Fatalf("provider message = %q, want %q", result.ProviderMessage, tt.wantMessage)
			}
			if !reflect.DeepEqual(result.NotDisabledIDs, []int64{1, 2}) {
				t.Fatalf("not disabled = %v, want [1 2]", result.NotDisabledIDs)
			}
			f.assertNoDeadMarks(t)
		})
	}
}

func TestDisableStockPrecheckFailureKeepsStock(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(*fakeProvider)
		wantErr error
	}{
		{"cdk not visible", func(p *fakeProvider) { p.hideAll = true }, zovocardcontract.ErrCDKNotVisible},
		{"provider unreachable", func(p *fakeProvider) {
			p.findErr = &zovocardcontract.ProviderError{Message: "request timeout", Uncertain: true}
		}, zovocardcontract.ErrProviderUnreachable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, zovocardapp.BindingInput{Plan: "plus"})
			f.importUnused(t, 1, 2)
			tt.prepare(f.provider)

			_, err := f.disableStock(2)

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if got := f.availableSecrets(t); got != 2 {
				t.Fatalf("available secrets = %d, want 2", got)
			}
			if len(f.provider.disableCalls) != 0 {
				t.Fatalf("disable calls = %v, want none", f.provider.disableCalls)
			}
		})
	}
}

func TestDisableStockRefusesWhenOlderCodesAreNotVisible(t *testing.T) {
	f := newFixture(t, zovocardapp.BindingInput{Plan: "plus"})
	f.importUnused(t, 1, 2)
	// 换了 API Key：旧码 1、2 新 Key 看不到；新码 3、4 后入库，卡密 ID 更大。
	f.provider.cdks = nil
	f.importUnused(t, 3, 4)

	_, err := f.disableStock(4)

	if !errors.Is(err, zovocardcontract.ErrCDKNotVisible) {
		t.Fatalf("err = %v, want %v", err, zovocardcontract.ErrCDKNotVisible)
	}
	if got := f.availableSecrets(t); got != 4 {
		t.Fatalf("available secrets = %d, want 4", got)
	}
	if len(f.provider.disableCalls) != 0 {
		t.Fatalf("disable calls = %v, want none", f.provider.disableCalls)
	}
}

func TestDisableStockWithoutProviderCalls(t *testing.T) {
	tests := []struct {
		name    string
		count   int
		stocked bool
		wantErr error
	}{
		{"count zero", 0, true, zovocardcontract.ErrCountInvalid},
		{"count over limit", 101, true, zovocardcontract.ErrCountInvalid},
		{"no held codes, one", 1, false, nil},
		{"no held codes, limit", 100, false, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, zovocardapp.BindingInput{Plan: "plus"})
			if tt.stocked {
				f.importUnused(t, 1)
			}
			f.provider.findCalls = nil

			result, err := f.disableStock(tt.count)

			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
			} else if err != nil || result.Outcome != zovocardapp.DisableOutcomeNone || result.Withdrawn != 0 {
				t.Fatalf("result=%+v err=%v, want outcome none and nothing withdrawn", result, err)
			}
			if len(f.provider.findCalls) != 0 || len(f.provider.disableCalls) != 0 {
				t.Fatalf("provider calls: find=%v disable=%v, want none", f.provider.findCalls, f.provider.disableCalls)
			}
		})
	}
}

func TestDisableStockLeavesOtherSKUAlone(t *testing.T) {
	f := newFixture(t, zovocardapp.BindingInput{Plan: "plus"})
	f.importUnused(t, 1)

	other := &productdomain.Product{
		CategoryID:      1,
		Slug:            "gpt-go-cdk",
		TitleJSON:       jsonmap.JSON{"zh-CN": "Go CDK"},
		PriceAmount:     money.FromDecimal(decimal.NewFromInt(8)),
		PurchaseType:    constants.ProductPurchaseMember,
		FulfillmentType: constants.FulfillmentTypeAuto,
		IsActive:        true,
	}
	if err := f.db.Create(other).Error; err != nil {
		t.Fatalf("create other product: %v", err)
	}
	otherSKU := &productdomain.ProductSKU{ProductID: other.ID, SKUCode: productdomain.DefaultSKUCode, PriceAmount: other.PriceAmount, IsActive: true}
	if err := f.db.Create(otherSKU).Error; err != nil {
		t.Fatalf("create other sku: %v", err)
	}
	otherBinding, err := f.service.CreateBinding(zovocardapp.BindingInput{Plan: "go", ProductID: other.ID, SKUID: otherSKU.ID})
	if err != nil {
		t.Fatalf("create other binding: %v", err)
	}
	// 另一个 SKU 的码后入库，卡密 ID 更大；不按 SKU 过滤的实现会先选中它们。
	for _, id := range []int64{11, 12} {
		f.provider.cdks = append(f.provider.cdks, zovocardcontract.CDK{ID: id, Code: fmt.Sprintf("ZC-%d-FULLCODE", id), Plan: "go", Status: "unused", FeeMinor: 15})
	}
	if _, err := f.service.SyncExisting(context.Background(), zovocardapp.SyncInput{BindingID: otherBinding.ID, Limit: 1000}); err != nil {
		t.Fatalf("sync other binding: %v", err)
	}

	result, err := f.disableStock(5)
	if err != nil {
		t.Fatalf("disable: %v", err)
	}

	if result.Withdrawn != 1 {
		t.Fatalf("withdrawn = %d, want 1: %+v", result.Withdrawn, result)
	}
	for _, id := range []int64{11, 12} {
		if secret := f.secretOf(t, id); secret.DeletedAt != nil || secret.Status != cardsecretdomain.StatusAvailable {
			t.Fatalf("cdk %d of the other sku must stay on sale: %+v", id, secret)
		}
	}
	if got := f.disabledRequested(); !reflect.DeepEqual(got, []int64{1}) {
		t.Fatalf("provider asked to disable %v, want [1]", got)
	}
}
