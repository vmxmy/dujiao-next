package domain

import (
	"reflect"
	"testing"
	"time"
)

func TestConfirmDead(t *testing.T) {
	held := HeldCode{CardSecretID: 7, ProviderCDKID: 42}
	tests := []struct {
		name   string
		id     int64
		status string
		want   bool
	}{
		{"different cdk id", 43, "consumed", false},
		{"still unused", 42, "unused", false},
		{"empty status", 42, "", false},
		{"unknown status", 42, "archived", false},
		{"reserved", 42, "reserved", true},
		{"consumed", 42, "consumed", true},
		{"review", 42, "review", true},
		{"frozen", 42, "frozen", true},
		{"disabled", 42, "disabled", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dead, ok := ConfirmDead(held, tt.id, tt.status)
			if ok != tt.want {
				t.Fatalf("ok = %v, want %v", ok, tt.want)
			}
			if ok && (dead.Held() != held || dead.Status() != tt.status) {
				t.Fatalf("dead code = %+v/%q", dead.Held(), dead.Status())
			}
		})
	}
}

func TestCheckoutRateCostOf(t *testing.T) {
	php := CheckoutRate{Currency: "PHP", MinorPerU: 5820}
	tests := []struct {
		name  string
		rate  CheckoutRate
		price CheckoutPrice
		cost  UMinor
		ok    bool
	}{
		{"php rounds up", php, CheckoutPrice{"PHP", 98214}, 1688, true},
		{"php exact", php, CheckoutPrice{"PHP", 5820}, 100, true},
		{"php one minor unit rounds up", php, CheckoutPrice{"PHP", 1}, 1, true},
		{"free plan", php, CheckoutPrice{"PHP", 0}, 0, true},
		{"usd needs no rate", CheckoutRate{}, CheckoutPrice{"USD", 250}, 250, true},
		{"rate unset", CheckoutRate{}, CheckoutPrice{"PHP", 98214}, 0, false},
		{"zero rate", CheckoutRate{Currency: "PHP"}, CheckoutPrice{"PHP", 98214}, 0, false},
		{"currency mismatch", CheckoutRate{Currency: "EUR", MinorPerU: 90}, CheckoutPrice{"PHP", 98214}, 0, false},
		{"price missing", php, CheckoutPrice{}, 0, false},
		{"negative price", php, CheckoutPrice{"PHP", -1}, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cost, ok := tt.rate.CostOf(tt.price)
			if cost != tt.cost || ok != tt.ok {
				t.Fatalf("CostOf = (%d, %v), want (%d, %v)", cost, ok, tt.cost, tt.ok)
			}
		})
	}
}

func TestAssessSolvency(t *testing.T) {
	php := CheckoutRate{Currency: "PHP", MinorPerU: 5820}
	prices := map[string]CheckoutPrice{"plus": {"PHP", 98214}, "go": {"PHP", 30000}}
	stock := map[string]PlanStock{"plus": {Unused: 10, ImportedUnused: 4}, "go": {Unused: 2}}

	tests := []struct {
		name      string
		stock     map[string]PlanStock
		prices    map[string]CheckoutPrice
		rate      CheckoutRate
		spendable UMinor
		status    string
		reason    string
		liability UMinor
	}{
		{"ok", stock, prices, php, 20000, SolvencyOK, "ok", 16880 + 2*516},
		{"exactly enough", stock, prices, php, 16880 + 2*516, SolvencyOK, "ok", 16880 + 2*516},
		{"short by one", stock, prices, php, 16880 + 2*516 - 1, SolvencyShort, "short", 16880 + 2*516},
		{"rate missing", stock, prices, CheckoutRate{}, 1_000_000, SolvencyUnknown, "unknown:rate_missing:PHP", 0},
		{"rate missing but already short on usd plan", map[string]PlanStock{"usd": {Unused: 3}, "plus": {Unused: 1}},
			map[string]CheckoutPrice{"usd": {"USD", 100}, "plus": {"PHP", 98214}}, CheckoutRate{}, 299, SolvencyShort, "short", 300},
		{"price missing from catalog", map[string]PlanStock{"ghost": {Unused: 1}}, prices, php, 100, SolvencyUnknown, "unknown:price_missing:ghost", 0},
		{"no stock", map[string]PlanStock{}, prices, php, 0, SolvencyOK, "ok", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := AssessSolvency(tt.stock, tt.prices, tt.rate, tt.spendable)
			if got.Status != tt.status || got.Reason() != tt.reason || got.Liability != tt.liability || got.Spendable != tt.spendable {
				t.Fatalf("got status=%s reason=%s liability=%d spendable=%d, want %s %s %d %d",
					got.Status, got.Reason(), got.Liability, got.Spendable, tt.status, tt.reason, tt.liability, tt.spendable)
			}
		})
	}
}

func TestAssessSolvencyPlanRows(t *testing.T) {
	got := AssessSolvency(
		map[string]PlanStock{"plus": {Unused: 2, ImportedUnused: 1}, "go": {Unused: 1}},
		map[string]CheckoutPrice{"plus": {"PHP", 98214}},
		CheckoutRate{Currency: "PHP", MinorPerU: 5820}, 10_000)
	want := []PlanLiability{
		{Plan: "go", Unused: 1},
		{Plan: "plus", Unused: 2, ImportedUnused: 1, Price: CheckoutPrice{"PHP", 98214}, CostMinor: 1688, Known: true, LiabilityMinor: 3376},
	}
	if !reflect.DeepEqual(got.Plans, want) {
		t.Fatalf("plans = %+v, want %+v", got.Plans, want)
	}
}

func TestPermit(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	fresh := now.Add(-5 * time.Minute)
	old := now.Add(-PermitFreshness - time.Second)
	tests := []struct {
		name  string
		state *ReconcileState
		want  RestockPermit
	}{
		{"never reconciled", nil, RestockPermit{Reason: "never"}},
		{"never succeeded", &ReconcileState{LastError: "boom"}, RestockPermit{Reason: "never"}},
		{"stale", &ReconcileState{SucceededAt: &old, Solvency: SolvencyOK}, RestockPermit{Reason: "stale"}},
		{"short", &ReconcileState{SucceededAt: &fresh, Solvency: SolvencyShort, VerdictReason: "short"}, RestockPermit{Reason: "short"}},
		{"unknown", &ReconcileState{SucceededAt: &fresh, Solvency: SolvencyUnknown, VerdictReason: "unknown:rate_missing:PHP"},
			RestockPermit{Reason: "unknown:rate_missing:PHP"}},
		{"unknown without detail", &ReconcileState{SucceededAt: &fresh, Solvency: SolvencyUnknown}, RestockPermit{Reason: "unknown"}},
		{"ok", &ReconcileState{SucceededAt: &fresh, Solvency: SolvencyOK, VerdictReason: "ok"}, RestockPermit{Allowed: true, Reason: "ok"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.state.Permit(now); got != tt.want {
				t.Fatalf("Permit = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestHeadroomClampsIssuableCount(t *testing.T) {
	state := &ReconcileState{SpendableMinor: 10_000, LiabilityMinor: 6_000}
	tests := []struct {
		name    string
		pending UMinor
		perCode UMinor
		want    int
	}{
		{"fits three", 0, 1_000, 4},
		{"pending issue jobs shrink it", 2_500, 1_000, 1},
		{"pending exceeds headroom", 4_000, 1_000, 0},
		{"pending beyond headroom stays zero", 9_000, 1_000, 0},
		{"unknown per-code cost", 0, 0, 0},
		{"rounds down", 0, 1_500, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IssuableWithin(state.Headroom(tt.pending), tt.perCode); got != tt.want {
				t.Fatalf("issuable = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestDueConditionAlerts(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	recent := now.Add(-time.Hour)
	expired := now.Add(-ConditionAlertCooldown)
	ok := ReconcileState{Solvency: SolvencyOK}
	short := ReconcileState{Solvency: SolvencyShort}
	shortAlerted := func(at time.Time) ReconcileState {
		s := short
		s.ShortfallAlertedAt = &at
		return s
	}
	unknown := ReconcileState{Solvency: SolvencyUnknown}
	unknownAlerted := unknown
	unknownAlerted.AttentionAlertedAt = &recent

	tests := []struct {
		name string
		prev *ReconcileState
		next ReconcileState
		want []string
	}{
		{"first run ok", nil, ok, nil},
		{"first run short", nil, short, []string{AlertShortfall}},
		{"flip to short", &ok, short, []string{AlertShortfall}},
		{"still short inside cooldown", &short, shortAlerted(recent), nil},
		{"still short after cooldown", &short, shortAlerted(expired), []string{AlertShortfall}},
		{"still short and never delivered", &short, short, []string{AlertShortfall}},
		{"short to ok recovers once", &short, ok, []string{AlertRecovered}},
		{"ok to ok", &ok, ok, nil},
		{"flip to unknown", &ok, unknown, []string{AlertAttention}},
		{"unknown inside cooldown", &unknown, unknownAlerted, nil},
		{"missing codes", &ok, ReconcileState{Solvency: SolvencyOK, MissingCount: 2}, []string{AlertAttention}},
		{"three failures in a row", &ReconcileState{Solvency: SolvencyOK, FailStreak: 2}, ReconcileState{Solvency: SolvencyOK, FailStreak: 3}, []string{AlertAttention}},
		{"two failures are not enough", &ok, ReconcileState{Solvency: SolvencyOK, FailStreak: 2}, nil},
		{"short and unknown reasons together", &ok, ReconcileState{Solvency: SolvencyShort, MissingCount: 1}, []string{AlertShortfall, AlertAttention}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := DueConditionAlerts(tt.prev, tt.next, now); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("alerts = %v, want %v", got, tt.want)
			}
		})
	}
}
