package application

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/modules/notification/contract"
	"github.com/dujiao-next/internal/modules/notification/domain"
	settingsmessaging "github.com/dujiao-next/internal/modules/settings/schema/messaging"
	settingsstorefront "github.com/dujiao-next/internal/modules/settings/schema/storefront"
	"github.com/dujiao-next/internal/queue"
)

type notificationSettingsStub struct {
	notification settingsmessaging.NotificationCenterSetting
	dashboard    settingsstorefront.DashboardSetting
}

func (s notificationSettingsStub) GetNotificationCenterSetting() (settingsmessaging.NotificationCenterSetting, error) {
	return s.notification, nil
}

func (s notificationSettingsStub) GetDashboardSetting() (settingsstorefront.DashboardSetting, error) {
	return s.dashboard, nil
}

type notificationEmailStub struct{}

func (notificationEmailStub) SendCustomEmail(recipient, _, _ string) error {
	if strings.Contains(recipient, "failure") {
		return errors.New("simulated email failure")
	}
	return nil
}

type notificationFeishuCall struct {
	appID         string
	appSecret     string
	receiveIDType string
	receiveID     string
	message       string
}

type notificationFeishuStub struct {
	calls []notificationFeishuCall
}

func (s *notificationFeishuStub) SendMessage(_ context.Context, appID, appSecret, receiveIDType, receiveID, message string) error {
	s.calls = append(s.calls, notificationFeishuCall{
		appID:         appID,
		appSecret:     appSecret,
		receiveIDType: receiveIDType,
		receiveID:     receiveID,
		message:       message,
	})
	if strings.Contains(receiveID, "failure") {
		return errors.New("simulated feishu failure")
	}
	return nil
}

type notificationQueueStub struct {
	deliveries []queue.NotificationDeliveryPayload
}

func (*notificationQueueStub) EnqueueNotificationDispatch(queue.NotificationDispatchPayload, int) error {
	return nil
}

func (s *notificationQueueStub) EnqueueNotificationDelivery(payload queue.NotificationDeliveryPayload, _ string, _ int) error {
	s.deliveries = append(s.deliveries, payload)
	return nil
}

// dispatchAndDeliverOnce 分发事件，并把产生的每个投递任务各执行一次。
func dispatchAndDeliverOnce(t *testing.T, service *Service, payload queue.NotificationDispatchPayload) map[string]error {
	t.Helper()
	queued := &notificationQueueStub{}
	service.queueClient = queued
	if err := service.Dispatch(context.Background(), "task-1", payload); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	results := make(map[string]error, len(queued.deliveries))
	for _, delivery := range queued.deliveries {
		results[delivery.Recipient] = service.Deliver(context.Background(), delivery, false)
	}
	return results
}

type notificationLogRepositoryStub struct {
	items []domain.NotificationLog
}

func (r *notificationLogRepositoryStub) Create(item *domain.NotificationLog) error {
	if item != nil {
		item.ID = uint(len(r.items) + 1)
		r.items = append(r.items, *item)
	}
	return nil
}

func (r *notificationLogRepositoryStub) UpdateResult(id uint, status, errorMessage string) error {
	r.items[id-1].Status = status
	r.items[id-1].ErrorMessage = errorMessage
	return nil
}

func (r *notificationLogRepositoryStub) ListAdmin(filter contract.LogListFilter) ([]domain.NotificationLog, int64, error) {
	result := make([]domain.NotificationLog, 0, len(r.items))
	for _, item := range r.items {
		if filter.EventType != "" && item.EventType != filter.EventType {
			continue
		}
		if filter.IsTest != nil && item.IsTest != *filter.IsTest {
			continue
		}
		result = append(result, item)
	}
	return result, int64(len(result)), nil
}

func setupLogService(t *testing.T) (*Service, *LogService) {
	t.Helper()
	logService := NewLogService(&notificationLogRepositoryStub{})
	setting := settingsmessaging.NotificationCenterSetting{
		DefaultLocale: constants.LocaleEnUS,
		Scenes: settingsmessaging.NotificationSceneSetting{
			OrderPaidSuccess: true,
			ExceptionAlert:   true,
		},
		Channels: settingsmessaging.NotificationChannelsSetting{
			Email: settingsmessaging.NotificationChannelSetting{
				Enabled:    true,
				Recipients: []string{"success@example.com", "failure@example.com"},
			},
		},
		Templates: settingsmessaging.NotificationTemplatesSetting{
			OrderPaidSuccess: settingsmessaging.NotificationSceneTemplate{
				ENUS: settingsmessaging.NotificationLocalizedTemplate{
					Title: "Order {{order_no}}",
					Body:  "Customer {{customer_email}}",
				},
			},
			ExceptionAlert: settingsmessaging.NotificationSceneTemplate{
				ENUS: settingsmessaging.NotificationLocalizedTemplate{
					Title: "Alert {{message}}",
					Body:  "{{message}}",
				},
			},
		},
	}
	service := NewService(notificationSettingsStub{notification: setting}, notificationEmailStub{}, nil, nil, logService, nil, nil)
	return service, logService
}

func TestServiceSendTestRecordsSuccessLog(t *testing.T) {
	service, logService := setupLogService(t)
	if err := service.SendTest(context.Background(), contract.TestSendInput{
		Channel: "email",
		Target:  "success@example.com",
		Scene:   constants.NotificationEventOrderPaidSuccess,
		Locale:  constants.LocaleEnUS,
	}); err != nil {
		t.Fatalf("SendTest failed: %v", err)
	}

	isTest := true
	items, total, err := logService.ListForAdmin(contract.LogListFilter{
		Page: 1, PageSize: 10, EventType: constants.NotificationEventOrderPaidSuccess, IsTest: &isTest,
	})
	if err != nil {
		t.Fatalf("list notification logs failed: %v", err)
	}
	if total != 1 || len(items) != 1 {
		t.Fatalf("expected 1 test log, total=%d len=%d", total, len(items))
	}
	if items[0].Status != notificationLogStatusSuccess || !items[0].IsTest {
		t.Fatalf("unexpected log: %#v", items[0])
	}
	if !strings.Contains(items[0].Title, "DJ202603230001") {
		t.Fatalf("title should include sample order no, got %s", items[0].Title)
	}
}

func TestServiceDispatchSingleEventRecordsPerRecipientResult(t *testing.T) {
	service, logService := setupLogService(t)
	results := dispatchAndDeliverOnce(t, service, queue.NotificationDispatchPayload{
		EventType: constants.NotificationEventOrderPaidSuccess,
		BizType:   constants.NotificationBizTypeOrder,
		BizID:     88,
		Locale:    constants.LocaleEnUS,
		Force:     true,
		Data: map[string]interface{}{
			"order_no":       "DJ-LOG-88",
			"customer_email": "member@example.com",
		},
	})
	if results["success@example.com"] != nil || !errors.Is(results["failure@example.com"], contract.ErrSendFailed) {
		t.Fatalf("only the failed recipient should be retried, got %v", results)
	}

	items, total, err := logService.ListForAdmin(contract.LogListFilter{Page: 1, PageSize: 10, EventType: constants.NotificationEventOrderPaidSuccess})
	if err != nil {
		t.Fatalf("list notification logs failed: %v", err)
	}
	if total != 2 || len(items) != 2 {
		t.Fatalf("expected 2 recipient logs, total=%d len=%d", total, len(items))
	}
	statuses := map[string]string{}
	for _, item := range items {
		statuses[item.Recipient] = item.Status
	}
	if statuses["success@example.com"] != notificationLogStatusSuccess {
		t.Fatalf("success recipient status mismatch: %v", statuses)
	}
	if statuses["failure@example.com"] != notificationLogStatusFailed {
		t.Fatalf("failure recipient status mismatch: %v", statuses)
	}
}

func TestServiceDispatchSingleEventSendsFeishuAndRecordsEachRecipient(t *testing.T) {
	logService := NewLogService(&notificationLogRepositoryStub{})
	feishuSender := &notificationFeishuStub{}
	setting := settingsmessaging.NotificationCenterDefaultSetting()
	setting.DefaultLocale = constants.LocaleZhCN
	setting.Channels.Feishu = settingsmessaging.FeishuNotificationChannelSetting{
		Enabled:       true,
		AppID:         "cli_demo",
		AppSecret:     "secret",
		ReceiveIDType: settingsmessaging.FeishuReceiveIDTypeChatID,
		Recipients:    []string{"oc_success", "oc_failure"},
	}
	service := NewService(notificationSettingsStub{notification: setting}, nil, nil, nil, logService, nil, feishuSender)

	results := dispatchAndDeliverOnce(t, service, queue.NotificationDispatchPayload{
		EventType: constants.NotificationEventOrderPaidSuccess,
		BizType:   constants.NotificationBizTypeOrder,
		BizID:     99,
		Locale:    constants.LocaleZhCN,
		Force:     true,
		Data: map[string]interface{}{
			"order_no":       "DJ-FEISHU-99",
			"customer_email": "member@example.com",
		},
	})
	if results["oc_success"] != nil || !errors.Is(results["oc_failure"], contract.ErrSendFailed) {
		t.Fatalf("expected only oc_failure to be retried, got %v", results)
	}
	if len(feishuSender.calls) != 2 {
		t.Fatalf("expected two feishu calls, got %d", len(feishuSender.calls))
	}
	firstCall := feishuSender.calls[0]
	if firstCall.appID != "cli_demo" || firstCall.appSecret != "secret" || firstCall.receiveIDType != settingsmessaging.FeishuReceiveIDTypeChatID {
		t.Fatalf("unexpected feishu credentials or id type: %#v", firstCall)
	}
	if !strings.Contains(firstCall.message, "DJ-FEISHU-99") {
		t.Fatalf("rendered feishu message missing order number: %q", firstCall.message)
	}

	items, total, listErr := logService.ListForAdmin(contract.LogListFilter{
		Page: 1, PageSize: 10, Channel: constants.NotificationChannelFeishu,
	})
	if listErr != nil {
		t.Fatalf("list feishu notification logs: %v", listErr)
	}
	if total != 2 || len(items) != 2 {
		t.Fatalf("expected two feishu logs, total=%d len=%d", total, len(items))
	}
	statuses := map[string]string{}
	for _, item := range items {
		statuses[item.Recipient] = item.Status
	}
	if statuses["oc_success"] != notificationLogStatusSuccess || statuses["oc_failure"] != notificationLogStatusFailed {
		t.Fatalf("unexpected feishu log statuses: %#v", statuses)
	}
}

func TestServiceDeliverStopsWhenRecipientWasRemoved(t *testing.T) {
	service, logService := setupLogService(t)
	err := service.Deliver(context.Background(), queue.NotificationDeliveryPayload{
		EventType: constants.NotificationEventExceptionAlert,
		Channel:   constants.NotificationChannelEmail,
		Recipient: "removed@example.com",
		Title:     "Alert",
		Body:      "Alert",
	}, false)
	if err != nil {
		t.Fatalf("a stopped delivery must not be retried, got %v", err)
	}
	items, _, _ := logService.ListForAdmin(contract.LogListFilter{})
	if len(items) != 1 || items[0].Status != notificationLogStatusFinalFailed || items[0].ErrorMessage != contract.ErrDeliveryStopped.Error() {
		t.Fatalf("stopped delivery must leave a final failure: %#v", items)
	}
}

type notificationCrashingEmailStub struct{}

func (notificationCrashingEmailStub) SendCustomEmail(string, string, string) error {
	panic("process killed while sending")
}

func TestServiceDeliverKeepsFinalFailureWhenLastAttemptCrashes(t *testing.T) {
	service, logService := setupLogService(t)
	service.emailService = notificationCrashingEmailStub{}
	delivery := queue.NotificationDeliveryPayload{
		EventType: constants.NotificationEventExceptionAlert,
		Channel:   constants.NotificationChannelEmail,
		Recipient: "success@example.com",
		Title:     "Alert",
		Body:      "Alert",
	}
	func() {
		defer func() { _ = recover() }()
		_ = service.Deliver(context.Background(), delivery, true)
	}()
	items, _, _ := logService.ListForAdmin(contract.LogListFilter{})
	if len(items) != 1 || items[0].Status != notificationLogStatusFinalFailed {
		t.Fatalf("crash during the last attempt must leave a final failure: %#v", items)
	}

	service.emailService = notificationEmailStub{}
	if err := service.Deliver(context.Background(), delivery, true); err != nil {
		t.Fatalf("deliver: %v", err)
	}
	items, _, _ = logService.ListForAdmin(contract.LogListFilter{})
	if len(items) != 2 || items[1].Status != notificationLogStatusSuccess || items[1].ErrorMessage != "" {
		t.Fatalf("a successful last attempt must be recorded as success: %#v", items)
	}
}
