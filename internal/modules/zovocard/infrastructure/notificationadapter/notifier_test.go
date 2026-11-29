package notificationadapter

import (
	"strings"
	"testing"

	"github.com/dujiao-next/internal/constants"
	notificationcontract "github.com/dujiao-next/internal/modules/notification/contract"
	zovocardcontract "github.com/dujiao-next/internal/modules/zovocard/contract"
	zovocarddomain "github.com/dujiao-next/internal/modules/zovocard/domain"
)

type captureEnqueuer struct {
	inputs []notificationcontract.EnqueueInput
}

func (c *captureEnqueuer) Enqueue(input notificationcontract.EnqueueInput) error {
	c.inputs = append(c.inputs, input)
	return nil
}

func TestNotifyEnqueuesForcedExceptionAlertInDefaultLocale(t *testing.T) {
	state := zovocarddomain.ReconcileState{SpendableMinor: 1005, LiabilityMinor: 5064}
	tests := []struct {
		locale string
		want   string
	}{
		{constants.LocaleZhCN, "已暂停自动补货"},
		{constants.LocaleZhTW, "已暫停自動補貨"},
		{constants.LocaleEnUS, "automatic restock is paused"},
	}
	for _, tt := range tests {
		t.Run(tt.locale, func(t *testing.T) {
			enqueuer := &captureEnqueuer{}
			notifier := New(enqueuer, func() string { return tt.locale })

			if err := notifier.Notify(zovocardcontract.Alert{Kind: zovocarddomain.AlertShortfall, State: state}); err != nil {
				t.Fatalf("notify: %v", err)
			}

			input := enqueuer.inputs[0]
			message, _ := input.Data["message"].(string)
			if input.EventType != constants.NotificationEventExceptionAlert || input.BizType != constants.NotificationBizTypeZovoCard ||
				!input.Force || input.Locale != tt.locale || !strings.Contains(message, tt.want) ||
				!strings.Contains(message, "10.05") || !strings.Contains(message, "50.64") {
				t.Fatalf("unexpected enqueue input: %+v", input)
			}
		})
	}
}

func TestAttentionAlertTellsAdminWhatToFix(t *testing.T) {
	enqueuer := &captureEnqueuer{}
	notifier := New(enqueuer, func() string { return constants.LocaleEnUS })
	state := zovocarddomain.ReconcileState{
		Solvency: zovocarddomain.SolvencyUnknown, VerdictReason: "unknown:rate_missing:PHP", MissingCount: 2,
	}

	if err := notifier.Notify(zovocardcontract.Alert{Kind: zovocarddomain.AlertAttention, State: state}); err != nil {
		t.Fatalf("notify: %v", err)
	}

	message, _ := enqueuer.inputs[0].Data["message"].(string)
	for _, want := range []string{"No PHP to U exchange rate", "2 on-sale codes", "API key"} {
		if !strings.Contains(message, want) {
			t.Fatalf("message %q missing %q", message, want)
		}
	}
}

func TestNewWithoutEnqueuerDisablesAlerts(t *testing.T) {
	if New(nil, func() string { return "" }) != nil {
		t.Fatal("want nil notifier when notifications are unavailable")
	}
}
