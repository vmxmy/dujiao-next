package integrationtest

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"testing"
	"time"

	cardsecretdomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
	cardsecretgormstore "github.com/dujiao-next/internal/modules/cardsecret/infrastructure/gormstore"
	zovocardapp "github.com/dujiao-next/internal/modules/zovocard/application"
	zovocardcontract "github.com/dujiao-next/internal/modules/zovocard/contract"
	zovocarddomain "github.com/dujiao-next/internal/modules/zovocard/domain"
)

var autoBinding = zovocardapp.BindingInput{
	Plan: "plus", AutoReplenish: true, LowStockThreshold: 9, TargetStock: 20, MaxPerRun: 50, DailyLimit: 100,
}

func (f *fixture) reconcile(t *testing.T) *zovocardapp.ReconcileView {
	t.Helper()
	view, err := f.service.ReconcileNow(context.Background())
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	return view
}

func (f *fixture) importUnused(t *testing.T, ids ...int64) {
	t.Helper()
	f.addUnused(ids...)
	if _, err := f.service.SyncExisting(context.Background(), zovocardapp.SyncInput{BindingID: f.binding.ID, Limit: 1000}); err != nil {
		t.Fatalf("sync: %v", err)
	}
}

func (f *fixture) addUnused(ids ...int64) {
	for _, id := range ids {
		f.provider.cdks = append(f.provider.cdks, zovocardcontract.CDK{
			ID: id, Code: fmt.Sprintf("ZC-%d-FULLCODE", id), Plan: "plus", Status: "unused", FeeMinor: 15,
		})
	}
}

func (f *fixture) setStatus(id int64, status string) {
	for i := range f.provider.cdks {
		if f.provider.cdks[i].ID == id {
			f.provider.cdks[i].Status = status
		}
	}
}

func (f *fixture) removeFromProvider(id int64) {
	kept := f.provider.cdks[:0]
	for _, cdk := range f.provider.cdks {
		if cdk.ID != id {
			kept = append(kept, cdk)
		}
	}
	f.provider.cdks = kept
}

func (f *fixture) imported(t *testing.T, providerID int64) zovocarddomain.ImportedCDK {
	t.Helper()
	var record zovocarddomain.ImportedCDK
	if err := f.db.Where("provider_cdk_id = ?", providerID).First(&record).Error; err != nil {
		t.Fatalf("imported cdk %d: %v", providerID, err)
	}
	return record
}

func (f *fixture) secretOf(t *testing.T, providerID int64) cardsecretdomain.Secret {
	t.Helper()
	var secret cardsecretdomain.Secret
	if err := f.db.First(&secret, f.imported(t, providerID).CardSecretID).Error; err != nil {
		t.Fatalf("secret of cdk %d: %v", providerID, err)
	}
	return secret
}

func (f *fixture) sellSecretOf(t *testing.T, providerID int64) {
	t.Helper()
	reserved, err := cardsecretgormstore.New(f.db).Reserve([]uint{f.imported(t, providerID).CardSecretID}, 99, time.Now())
	if err != nil || reserved != 1 {
		t.Fatalf("reserve secret of cdk %d: reserved=%d err=%v", providerID, reserved, err)
	}
}

func (f *fixture) setSpendable(value string) { f.provider.spendable = value }

func TestReconcileWithdrawsOnlyConfirmedDead(t *testing.T) {
	f := newFixture(t, zovocardapp.BindingInput{Plan: "plus"})
	f.importUnused(t, 1, 2, 3)
	f.setStatus(2, "consumed")
	f.removeFromProvider(3)

	view := f.reconcile(t)

	state := view.State
	if state.HeldCount != 3 || state.WithdrawnCount != 1 || state.MissingCount != 1 || state.SoldDeadCount != 0 || state.LastError != "" {
		t.Fatalf("unexpected state: %+v", state)
	}
	for id, wantDeleted := range map[int64]bool{1: false, 2: true, 3: false} {
		if got := f.secretOf(t, id).DeletedAt != nil; got != wantDeleted {
			t.Fatalf("cdk %d off sale = %v, want %v", id, got, wantDeleted)
		}
	}
	dead := f.imported(t, 2)
	if dead.DeadStatus != "consumed" || !dead.Withdrawn || dead.DeadAt == nil {
		t.Fatalf("dead record not marked: %+v", dead)
	}
	if untouched := f.imported(t, 3); untouched.DeadStatus != "" || untouched.Withdrawn {
		t.Fatalf("invisible code must not be marked dead: %+v", untouched)
	}
	if got := f.availableSecrets(t); got != 2 {
		t.Fatalf("available secrets = %d, want 2", got)
	}
	if len(view.DeadCodes) != 1 || view.DeadCodes[0].ProviderCDKID != 2 || !view.DeadCodes[0].Withdrawn || view.DeadCodes[0].DeadStatus != "consumed" {
		t.Fatalf("dead codes = %+v", view.DeadCodes)
	}
	if want := []string{zovocarddomain.AlertDeadCodes, zovocarddomain.AlertAttention}; !reflect.DeepEqual(f.notifier.kinds(), want) {
		t.Fatalf("alerts = %v, want %v", f.notifier.kinds(), want)
	}
}

func TestReconcileInvisibleKeyWithdrawsNothing(t *testing.T) {
	f := newFixture(t, zovocardapp.BindingInput{Plan: "plus"})
	f.importUnused(t, 1, 2, 3)
	if err := f.db.Model(&zovocarddomain.ImportedCDK{}).Where("provider_cdk_id = ?", 3).Update("card_secret_id", 0).Error; err != nil {
		t.Fatalf("simulate legacy record: %v", err)
	}
	f.provider.hideAll = true

	state := f.reconcile(t).State

	if state.WithdrawnCount != 0 || state.MissingCount != 2 || state.UnlinkedCount != 1 || state.HeldCount != 2 {
		t.Fatalf("unexpected state: %+v", state)
	}
	if got := f.availableSecrets(t); got != 3 {
		t.Fatalf("available secrets = %d, want all 3 kept on sale", got)
	}
}

func TestReconcileScanIncompleteWithdrawsNothing(t *testing.T) {
	const codes = 202 // one of them turns consumed, leaving 201 unused: two pages
	tests := []struct {
		name  string
		fault func(page int, items []zovocardcontract.CDK, total int) ([]zovocardcontract.CDK, int, error)
	}{
		{"second page is rate limited", func(page int, items []zovocardcontract.CDK, total int) ([]zovocardcontract.CDK, int, error) {
			if page == 2 {
				return nil, 0, &zovocardcontract.ProviderError{HTTPStatus: 429, Message: "too many requests"}
			}
			return items, total, nil
		}},
		{"total drifts between pages", func(page int, items []zovocardcontract.CDK, total int) ([]zovocardcontract.CDK, int, error) {
			if page == 2 {
				return items, total + 1, nil
			}
			return items, total, nil
		}},
		{"duplicate item hides a missing one", func(page int, items []zovocardcontract.CDK, total int) ([]zovocardcontract.CDK, int, error) {
			if page == 2 {
				return []zovocardcontract.CDK{{ID: 1, Plan: "plus", Status: "unused"}}, total, nil
			}
			return items, total, nil
		}},
		{"last page is short", func(page int, items []zovocardcontract.CDK, total int) ([]zovocardcontract.CDK, int, error) {
			if page == 2 {
				return nil, total, nil
			}
			return items, total, nil
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, zovocardapp.BindingInput{Plan: "plus"})
			f.setSpendable("100000.00")
			ids := make([]int64, 0, codes)
			for id := int64(1); id <= codes; id++ {
				ids = append(ids, id)
			}
			f.importUnused(t, ids...)
			before := f.reconcile(t).State
			if before.Solvency != zovocarddomain.SolvencyOK || before.SucceededAt == nil {
				t.Fatalf("baseline run must succeed: %+v", before)
			}
			f.setStatus(5, "consumed")
			f.provider.findCalls = nil
			f.provider.scanFault = tt.fault

			after := f.reconcile(t).State

			if len(f.provider.findCalls) != 0 {
				t.Fatalf("incomplete scan must not confirm anything, asked about %v", f.provider.findCalls)
			}
			if f.secretOf(t, 5).DeletedAt != nil || after.WithdrawnCount != 0 {
				t.Fatalf("incomplete scan must not withdraw: %+v", after)
			}
			if after.LastError == "" || after.FailStreak != 1 {
				t.Fatalf("failure not recorded: error=%q streak=%d", after.LastError, after.FailStreak)
			}
			if after.Solvency != before.Solvency || !after.SucceededAt.Equal(*before.SucceededAt) ||
				after.LiabilityMinor != before.LiabilityMinor || !reflect.DeepEqual(after.Plans, before.Plans) {
				t.Fatalf("solvency must stay as last known\nbefore %+v\nafter  %+v", before, after)
			}
		})
	}
}

func TestReconcileFirstRunFailureLeavesRestockBlocked(t *testing.T) {
	f := newFixture(t, zovocardapp.BindingInput{Plan: "plus"})
	f.provider.scanFault = func(int, []zovocardcontract.CDK, int) ([]zovocardcontract.CDK, int, error) {
		return nil, 0, &zovocardcontract.ProviderError{HTTPStatus: 401, Message: "invalid api key"}
	}

	view := f.reconcile(t)

	if view.State == nil || view.State.SucceededAt != nil || view.State.LastError == "" || view.State.Solvency != zovocarddomain.SolvencyUnknown {
		t.Fatalf("unexpected state: %+v", view.State)
	}
	if view.RestockPermit.Allowed || !view.Stale {
		t.Fatalf("permit=%+v stale=%v, want blocked and stale", view.RestockPermit, view.Stale)
	}
	if want := []string{zovocarddomain.AlertAttention}; !reflect.DeepEqual(f.notifier.kinds(), want) {
		t.Fatalf("alerts = %v, want %v", f.notifier.kinds(), want)
	}
}

func TestReconcileKeepsSoldCodeOnSale(t *testing.T) {
	f := newFixture(t, zovocardapp.BindingInput{Plan: "plus"})
	f.importUnused(t, 1, 2)
	f.setStatus(2, "consumed")
	f.provider.onFind = func(id int64) {
		if id == 2 {
			f.sellSecretOf(t, 2)
		}
	}

	view := f.reconcile(t)

	secret := f.secretOf(t, 2)
	if secret.Status != cardsecretdomain.StatusReserved || secret.DeletedAt != nil {
		t.Fatalf("sold code must stay with its order: %+v", secret)
	}
	record := f.imported(t, 2)
	if record.DeadStatus != "consumed" || record.Withdrawn {
		t.Fatalf("sold dead code must be flagged for after-sales: %+v", record)
	}
	if view.State.WithdrawnCount != 0 || view.State.SoldDeadCount != 1 {
		t.Fatalf("unexpected counts: %+v", view.State)
	}
	if len(f.notifier.alerts) == 0 || f.notifier.alerts[0].Kind != zovocarddomain.AlertDeadCodes || f.notifier.alerts[0].Dead[0].Withdrawn {
		t.Fatalf("dead code alert must report the sold code: %+v", f.notifier.alerts)
	}
}

func TestReconcileCountsSoldButUnredeemedCodes(t *testing.T) {
	f := newFixture(t, zovocardapp.BindingInput{Plan: "plus"})
	f.importUnused(t, 1, 2)
	f.addUnused(3)
	f.sellSecretOf(t, 2)

	state := f.reconcile(t).State

	if state.SoldUnredeemedCount != 1 {
		t.Fatalf("sold unredeemed = %d, want 1", state.SoldUnredeemedCount)
	}
	want := []zovocarddomain.PlanLiability{{
		Plan: "plus", Unused: 3, ImportedUnused: 2, Price: zovocarddomain.CheckoutPrice{Currency: "PHP", AmountMinor: 98214},
		CostMinor: 1688, Known: true, LiabilityMinor: 3 * 1688,
	}}
	if !reflect.DeepEqual(state.Plans, want) || state.LiabilityMinor != 3*1688 {
		t.Fatalf("plans = %+v liability = %d, want %+v", state.Plans, state.LiabilityMinor, want)
	}
}

func TestReconcileConfirmCursorRotatesAcrossRuns(t *testing.T) {
	f := newFixture(t, zovocardapp.BindingInput{Plan: "plus"})
	ids := make([]int64, 0, 70)
	for id := int64(1); id <= 70; id++ {
		ids = append(ids, id)
	}
	f.importUnused(t, ids...)
	f.provider.unlisted = map[int64]bool{}
	for _, id := range ids {
		f.provider.unlisted[id] = true
	}

	rangeOf := func(from, to int64) []int64 {
		var out []int64
		for id := from; id <= to; id++ {
			out = append(out, id)
		}
		return out
	}
	runs := []struct {
		wantAsked      []int64
		wantUnverified int
	}{
		{rangeOf(1, 30), 40},
		{rangeOf(31, 60), 40},
		{append(rangeOf(61, 70), rangeOf(1, 20)...), 40},
	}
	for i, run := range runs {
		f.provider.findCalls = nil
		state := f.reconcile(t).State
		if !reflect.DeepEqual(f.provider.findCalls, run.wantAsked) {
			t.Fatalf("run %d asked %v, want %v", i+1, f.provider.findCalls, run.wantAsked)
		}
		if state.UnverifiedCount != run.wantUnverified || state.WithdrawnCount != 0 {
			t.Fatalf("run %d state: %+v", i+1, state)
		}
	}
}

func TestShortfallPausesNewIssueButNotUncertainRetry(t *testing.T) {
	f := newFixture(t, zovocardapp.BindingInput{Plan: "plus", AutoReplenish: true, LowStockThreshold: 8, TargetStock: 10, MaxPerRun: 50, DailyLimit: 100})
	f.importUnused(t, 1, 2, 3)
	f.setSpendable("0.10")
	view := f.reconcile(t)
	if view.State.Solvency != zovocarddomain.SolvencyShort || view.RestockPermit.Allowed || view.RestockPermit.Reason != "short" {
		t.Fatalf("want short and blocked: state=%+v permit=%+v", view.State, view.RestockPermit)
	}
	if want := []string{zovocarddomain.AlertShortfall}; !reflect.DeepEqual(f.notifier.kinds(), want) {
		t.Fatalf("alerts = %v, want %v", f.notifier.kinds(), want)
	}

	f.provider.issueErrs = []error{&zovocardcontract.ProviderError{Message: "request timeout", Uncertain: true}}
	if _, err := f.service.IssueNew(context.Background(), zovocardapp.IssueInput{BindingID: f.binding.ID, Count: 2}); err == nil {
		t.Fatalf("want uncertain issue error")
	}
	f.service.RunAutoReplenish(context.Background())
	if len(f.provider.issueKeys) != 2 || f.provider.issueKeys[0] != f.provider.issueKeys[1] {
		t.Fatalf("uncertain job must be retried with its own key while paused, keys=%v", f.provider.issueKeys)
	}
	if got := f.availableSecrets(t); got != 5 {
		t.Fatalf("available after retry = %d, want 5", got)
	}
	f.service.RunAutoReplenish(context.Background())
	if len(f.provider.issueKeys) != 2 {
		t.Fatalf("paused restock must not issue new codes, keys=%v", f.provider.issueKeys)
	}

	f.setSpendable("1000.00")
	view = f.reconcile(t)
	if view.State.Solvency != zovocarddomain.SolvencyOK || !view.RestockPermit.Allowed {
		t.Fatalf("want ok after top up: state=%+v permit=%+v", view.State, view.RestockPermit)
	}
	if want := []string{zovocarddomain.AlertShortfall, zovocarddomain.AlertRecovered}; !reflect.DeepEqual(f.notifier.kinds(), want) {
		t.Fatalf("alerts = %v, want %v", f.notifier.kinds(), want)
	}
	f.service.RunAutoReplenish(context.Background())
	if len(f.provider.issueKeys) != 3 || f.provider.issueRequests[2].Count != 5 {
		t.Fatalf("restock must resume and top up to target, requests=%+v", f.provider.issueRequests)
	}
}

func TestRestockPermitBlocksNewIssue(t *testing.T) {
	tests := []struct {
		name       string
		prepare    func(t *testing.T, f *fixture)
		wantReason string
	}{
		{"never reconciled", func(*testing.T, *fixture) {}, "never"},
		{"stale", func(t *testing.T, f *fixture) {
			f.reconcile(t)
			old := time.Now().Add(-2 * zovocarddomain.PermitFreshness)
			if err := f.db.Model(&zovocarddomain.ReconcileState{}).Where("id = ?", 1).Update("succeeded_at", old).Error; err != nil {
				t.Fatalf("age state: %v", err)
			}
		}, "stale"},
		{"exchange rate missing", func(t *testing.T, f *fixture) {
			f.addUnused(1)
			if _, err := f.service.SaveConfig(zovocardapp.SaveConfigInput{}); err != nil {
				t.Fatalf("clear rate: %v", err)
			}
			f.reconcile(t)
		}, "unknown:rate_missing:PHP"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, zovocardapp.BindingInput{Plan: "plus", AutoReplenish: true, LowStockThreshold: 2, TargetStock: 10, MaxPerRun: 50, DailyLimit: 50})
			tt.prepare(t, f)
			view, err := f.service.GetReconcile()
			if err != nil || view.RestockPermit.Allowed || view.RestockPermit.Reason != tt.wantReason {
				t.Fatalf("permit = %+v err=%v, want blocked with %q", view.RestockPermit, err, tt.wantReason)
			}

			f.service.RunAutoReplenish(context.Background())

			if len(f.provider.issueKeys) != 0 {
				t.Fatalf("blocked restock issued codes: %v", f.provider.issueKeys)
			}
		})
	}
}

func TestAutoReplenishIsClampedByHeadroom(t *testing.T) {
	f := newFixture(t, autoBinding)
	f.setSpendable("100.00")
	f.reconcile(t)

	// 单张成本 = 兑换 1688 + 服务费 15 = 1703 U 分；10000 U 分的余量最多发 5 张。
	f.service.RunAutoReplenish(context.Background())
	if len(f.provider.issueRequests) != 1 || f.provider.issueRequests[0].Count != 5 {
		t.Fatalf("first run requests = %+v, want one request for 5 codes", f.provider.issueRequests)
	}

	// 这 5 张发在对账快照之后，成本必须从余量里扣掉，否则会再发一批超出余额的码。
	f.service.RunAutoReplenish(context.Background())
	if len(f.provider.issueRequests) != 1 {
		t.Fatalf("pending issue cost must exhaust the headroom, requests = %+v", f.provider.issueRequests)
	}
}

func TestDeadCodeAlertIsRetriedUntilSent(t *testing.T) {
	f := newFixture(t, zovocardapp.BindingInput{Plan: "plus"})
	f.importUnused(t, 1, 2)
	f.setStatus(2, "consumed")
	f.notifier.failNext = 1

	first := f.reconcile(t).State
	if len(f.notifier.alerts) != 0 || first.DeadNotifiedThrough != nil {
		t.Fatalf("failed delivery must not advance the watermark: alerts=%v through=%v", f.notifier.kinds(), first.DeadNotifiedThrough)
	}

	f.reconcile(t)
	f.reconcile(t)
	if want := []string{zovocarddomain.AlertDeadCodes}; !reflect.DeepEqual(f.notifier.kinds(), want) {
		t.Fatalf("alerts = %v, want exactly one dead code alert", f.notifier.kinds())
	}
}

func TestDeadCodeAlertIncludesFullBacklogAboveRecentLimit(t *testing.T) {
	f := newFixture(t, zovocardapp.BindingInput{Plan: "plus"})
	ids := make([]int64, 60)
	for i := range ids {
		ids[i] = int64(i + 1)
	}
	f.importUnused(t, ids...)
	for _, id := range ids {
		f.setStatus(id, "consumed")
	}
	f.notifier.failNext = 2

	// 前两轮各确认下架 30 张失效码，但告警投递均失败，水位线不得前移。
	for round := 1; round <= 2; round++ {
		state := f.reconcile(t).State
		if state.WithdrawnCount != 30 {
			t.Fatalf("round %d withdrawn = %d, want 30", round, state.WithdrawnCount)
		}
		if len(f.notifier.alerts) != 0 || state.DeadNotifiedThrough != nil {
			t.Fatalf("round %d failed delivery must not advance watermark: alerts=%v through=%v", round, f.notifier.kinds(), state.DeadNotifiedThrough)
		}
	}

	// 第三轮投递成功：一次告警覆盖全部 60 张失效码，水位线推进到其中最新的 dead_at。
	third := f.reconcile(t)
	if want := []string{zovocarddomain.AlertDeadCodes}; !reflect.DeepEqual(f.notifier.kinds(), want) {
		t.Fatalf("alerts after third run = %v, want %v", f.notifier.kinds(), want)
	}
	deadAlert := f.notifier.alerts[0].Dead
	if len(deadAlert) != 60 {
		t.Fatalf("dead alert count = %d, want 60", len(deadAlert))
	}
	var latestDeadAt time.Time
	notified := make(map[int64]int, 60)
	for _, record := range deadAlert {
		notified[record.ProviderCDKID]++
		if record.DeadAt == nil {
			t.Fatalf("cdk %d missing dead_at", record.ProviderCDKID)
		}
		if record.DeadAt.After(latestDeadAt) {
			latestDeadAt = *record.DeadAt
		}
	}
	if len(notified) != 60 {
		t.Fatalf("distinct notified codes = %d, want 60", len(notified))
	}
	for _, id := range ids {
		if notified[id] != 1 {
			t.Fatalf("cdk %d notified %d times, want 1", id, notified[id])
		}
	}
	if third.State.DeadNotifiedThrough == nil || !third.State.DeadNotifiedThrough.Equal(latestDeadAt) {
		t.Fatalf("watermark = %v, want %v", third.State.DeadNotifiedThrough, latestDeadAt)
	}

	// 第四轮不重复通知，且后台对账视图仍只列最近 50 条失效码。
	fourth := f.reconcile(t)
	if want := []string{zovocarddomain.AlertDeadCodes}; !reflect.DeepEqual(f.notifier.kinds(), want) {
		t.Fatalf("alerts after fourth run = %v, want no duplicate alert", f.notifier.kinds())
	}
	if len(fourth.DeadCodes) != 50 {
		t.Fatalf("reconcile view dead codes = %d, want 50", len(fourth.DeadCodes))
	}
}

func TestSaveConfigValidatesCheckoutRate(t *testing.T) {
	f := newFixture(t, zovocardapp.BindingInput{Plan: "plus"})
	tests := []struct {
		name     string
		currency string
		rate     int64
		valid    bool
	}{
		{"unset", "", 0, true},
		{"valid", "PHP", 5820, true},
		{"lowercase currency", "php", 5820, false},
		{"two letter currency", "PH", 5820, false},
		{"negative rate", "PHP", -1, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			view, err := f.service.SaveConfig(zovocardapp.SaveConfigInput{CheckoutCurrency: tt.currency, CheckoutMinorPerU: tt.rate})
			if tt.valid {
				if err != nil || view.CheckoutCurrency != tt.currency || view.CheckoutMinorPerU != tt.rate {
					t.Fatalf("view=%+v err=%v", view, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("want ErrConfigInvalid")
			}
		})
	}
}

func TestReconcileViewJSONUsesContractFieldNames(t *testing.T) {
	f := newFixture(t, zovocardapp.BindingInput{Plan: "plus"})
	f.importUnused(t, 1, 2)
	f.setStatus(2, "consumed")
	view := f.reconcile(t)

	raw, err := json.Marshal(view)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	keysOf := func(value any) []string {
		keys := make([]string, 0)
		for key := range value.(map[string]any) {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		return keys
	}
	state := decoded["state"].(map[string]any)
	checks := []struct {
		name string
		got  []string
		want []string
	}{
		{"view", keysOf(decoded), []string{"dead_codes", "restock_permit", "stale", "state"}},
		{"state", keysOf(state), []string{
			"fail_streak", "held_count", "last_error", "last_run_at", "liability_minor", "missing_count", "plans",
			"sold_dead_count", "sold_unredeemed_count", "solvency", "spendable_minor", "succeeded_at", "unlinked_count",
			"unverified_count", "updated_at", "verdict_reason", "withdrawn_count",
		}},
		{"plan", keysOf(state["plans"].([]any)[0]), []string{"cost_minor", "imported_unused", "known", "liability_minor", "plan", "price", "unused"}},
		{"price", keysOf(state["plans"].([]any)[0].(map[string]any)["price"]), []string{"amount_minor", "currency"}},
		{"permit", keysOf(decoded["restock_permit"]), []string{"allowed", "reason"}},
		{"dead code", keysOf(decoded["dead_codes"].([]any)[0]), []string{
			"card_secret_id", "dead_at", "dead_status", "plan", "product_id", "provider_cdk_id", "sku_id", "withdrawn",
		}},
	}
	for _, check := range checks {
		if !reflect.DeepEqual(check.got, check.want) {
			t.Errorf("%s keys = %v, want %v", check.name, check.got, check.want)
		}
	}

	config, err := f.service.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	rawConfig, _ := json.Marshal(config)
	var decodedConfig map[string]any
	_ = json.Unmarshal(rawConfig, &decodedConfig)
	if decodedConfig["checkout_currency"] != "PHP" || decodedConfig["checkout_minor_per_u"] != float64(5820) {
		t.Errorf("config json = %s", rawConfig)
	}
}

func TestReconcileSoldUnredeemedIgnoresDeletedUnsoldSecrets(t *testing.T) {
	f := newFixture(t, zovocardapp.BindingInput{Plan: "plus"})
	f.importUnused(t, 1, 2, 3, 4)
	f.deleteSecretsOf(t, 1)
	f.sellSecretOf(t, 2)
	if used, err := cardsecretgormstore.New(f.db).MarkUsed([]uint{f.imported(t, 3).CardSecretID}, 98, time.Now()); err != nil || used != 1 {
		t.Fatalf("mark used: used=%d err=%v", used, err)
	}
	f.deleteSecretsOf(t, 3)

	state := f.reconcile(t).State

	if state.SoldUnredeemedCount != 2 {
		t.Fatalf("sold unredeemed = %d, want 2 (reserved and used, never deleted-unsold or live)", state.SoldUnredeemedCount)
	}
}
