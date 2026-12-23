package integrationtest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dujiao-next/internal/app/container"
	"github.com/dujiao-next/internal/app/jobs/consumer"
	"github.com/dujiao-next/internal/cache"
	"github.com/dujiao-next/internal/config"
	"github.com/dujiao-next/internal/constants"
	dashboardcontract "github.com/dujiao-next/internal/modules/dashboard/contract"
	notificationapp "github.com/dujiao-next/internal/modules/notification/application"
	"github.com/dujiao-next/internal/modules/notification/contract"
	"github.com/dujiao-next/internal/modules/notification/domain"
	"github.com/dujiao-next/internal/modules/notification/infrastructure/asyncqueue"
	notificationstore "github.com/dujiao-next/internal/modules/notification/infrastructure/gormstore"
	notificationsmtp "github.com/dujiao-next/internal/modules/notification/infrastructure/smtp"
	settingsmessaging "github.com/dujiao-next/internal/modules/settings/schema/messaging"
	settingsstorefront "github.com/dujiao-next/internal/modules/settings/schema/storefront"
	"github.com/dujiao-next/internal/queue"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/glebarez/sqlite"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const (
	retryDelay = 200 * time.Millisecond
	// redisTestDB 会在每个用例开始时清空。
	redisTestDB = 15
)

type settingsStub struct {
	notification settingsmessaging.NotificationCenterSetting
}

func (s settingsStub) GetNotificationCenterSetting() (settingsmessaging.NotificationCenterSetting, error) {
	return s.notification, nil
}

func (s settingsStub) GetDashboardSetting() (settingsstorefront.DashboardSetting, error) {
	return settingsstorefront.DefaultDashboardSetting(), nil
}

// flakyChat 模拟 Telegram 与飞书：指定收件人先失败若干次再成功。
type flakyChat struct {
	mu        sync.Mutex
	failures  map[string]int
	delivered map[string]int
}

func newFlakyChat(failures map[string]int) *flakyChat {
	return &flakyChat{failures: failures, delivered: map[string]int{}}
}

func (c *flakyChat) send(recipient string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failures[recipient] > 0 {
		c.failures[recipient]--
		return errors.New("temporary failure")
	}
	c.delivered[recipient]++
	return nil
}

func (c *flakyChat) received(recipient string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.delivered[recipient]
}

type telegramStub struct{ *flakyChat }

func (s telegramStub) SendMessage(_ context.Context, chatID, _ string) error { return s.send(chatID) }

type feishuStub struct{ *flakyChat }

func (s feishuStub) SendMessage(_ context.Context, _, _, _, receiveID, _ string) error {
	return s.send(receiveID)
}

type dashboardStub struct{}

func (dashboardStub) LoadDashboardAlertSetting() settingsstorefront.DashboardAlertSetting {
	return settingsstorefront.DefaultDashboardSetting().Alert
}

func (dashboardStub) GetInventoryAlertItems(context.Context, int64) ([]dashboardcontract.InventoryAlertRow, error) {
	return []dashboardcontract.InventoryAlertRow{{ProductID: 1, SKUID: 1, AlertType: constants.NotificationAlertTypeLowStockProducts}}, nil
}

func (dashboardStub) GetPaymentOrderAlertCounts(context.Context, time.Time, time.Time) (dashboardcontract.PaymentOrderAlertCountsRow, error) {
	return dashboardcontract.PaymentOrderAlertCountsRow{}, nil
}

// crashingQueue 模拟分发进程在占用去重键之后、投递任务入队之前退出一次。
type crashingQueue struct {
	contract.DispatchQueue
	crashed bool
}

func (q *crashingQueue) EnqueueNotificationDelivery(payload queue.NotificationDeliveryPayload, deliveryID string, maxRetry int) error {
	if !q.crashed {
		q.crashed = true
		return errors.New("process exited before enqueueing")
	}
	return q.DispatchQueue.EnqueueNotificationDelivery(payload, deliveryID, maxRetry)
}

type harness struct {
	smtp     *fakeSMTPServer
	telegram *flakyChat
	feishu   *flakyChat
	service  *notificationapp.Service
	queue    *crashingQueue
	logs     *notificationstore.LogStore
}

func newHarness(t *testing.T, channels settingsmessaging.NotificationChannelsSetting, telegram, feishu *flakyChat) *harness {
	t.Helper()
	addr := strings.TrimSpace(os.Getenv("TEST_REDIS_ADDR"))
	if addr == "" {
		t.Skip("set TEST_REDIS_ADDR to run notification delivery tests against a real queue")
	}
	host, rawPort, found := strings.Cut(addr, ":")
	require.True(t, found)
	port, err := strconv.Atoi(rawPort)
	require.NoError(t, err)

	require.NoError(t, cache.InitRedis(&config.RedisConfig{Enabled: true, Host: host, Port: port, DB: redisTestDB, Prefix: "notification-test"}))
	require.NoError(t, cache.Client().FlushDB(context.Background()).Err())

	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:notification_%d?mode=memory&cache=shared", time.Now().UnixNano())), &gorm.Config{})
	require.NoError(t, err)
	raw, err := db.DB()
	require.NoError(t, err)
	raw.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&domain.NotificationLog{}))
	logs := notificationstore.NewLogStore(db)

	setting := settingsmessaging.NotificationCenterDefaultSetting()
	setting.Scenes.ExceptionAlert = true
	setting.Channels = channels

	server := startFakeSMTPServer(t)
	mailer := notificationsmtp.New(&config.EmailConfig{Enabled: true, Host: "127.0.0.1", Port: server.addr.Port, From: "alerts@example.test"})

	queueConfig := &config.QueueConfig{Enabled: true, Host: host, Port: port, DB: redisTestDB}
	client, err := queue.NewClient(queueConfig)
	require.NoError(t, err)
	dispatchQueue := &crashingQueue{DispatchQueue: asyncqueue.New(client), crashed: true}
	service := notificationapp.NewService(
		settingsStub{notification: setting}, mailer, dispatchQueue, dashboardStub{},
		notificationapp.NewLogService(logs), telegramStub{telegram}, feishuStub{feishu},
	)

	opt, _ := queue.BuildServerConfig(queueConfig)
	worker := asynq.NewServer(opt, asynq.Config{
		Concurrency:              4,
		LogLevel:                 asynq.FatalLevel,
		TaskCheckInterval:        20 * time.Millisecond,
		DelayedTaskCheckInterval: 50 * time.Millisecond,
		RetryDelayFunc:           func(int, error, *asynq.Task) time.Duration { return retryDelay },
	})
	mux := asynq.NewServeMux()
	consumer.New(&container.Container{NotificationService: service}).Register(mux)
	require.NoError(t, worker.Start(mux))
	t.Cleanup(func() {
		worker.Shutdown()
		_ = client.Close()
		_ = raw.Close()
	})
	return &harness{smtp: server, telegram: telegram, feishu: feishu, service: service, queue: dispatchQueue, logs: logs}
}

func (h *harness) logStatuses(t *testing.T, recipient string) []string {
	t.Helper()
	items, _, err := h.logs.ListAdmin(contract.LogListFilter{Page: 1, PageSize: 100})
	require.NoError(t, err)
	statuses := make([]string, 0, len(items))
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Recipient == recipient {
			statuses = append(statuses, items[i].Status)
		}
	}
	return statuses
}

func emailChannel(recipients ...string) settingsmessaging.NotificationChannelsSetting {
	return settingsmessaging.NotificationChannelsSetting{
		Email: settingsmessaging.NotificationChannelSetting{Enabled: true, Recipients: recipients},
	}
}

func alert(bizID uint) contract.EnqueueInput {
	return contract.EnqueueInput{
		EventType: constants.NotificationEventExceptionAlert,
		BizType:   constants.NotificationBizTypeOrder,
		BizID:     bizID,
		Data:      jsonmap.JSON{"message": "虚构告警"},
	}
}

func TestEmailAlertIsResentOnceAfterSMTPRecovers(t *testing.T) {
	h := newHarness(t, emailChannel("ops@example.test"), newFlakyChat(nil), newFlakyChat(nil))
	h.smtp.setDown(true)
	require.NoError(t, h.service.Enqueue(alert(1)))
	require.Eventually(t, func() bool { return len(h.logStatuses(t, "ops@example.test")) > 0 }, 5*time.Second, 20*time.Millisecond)
	h.smtp.setDown(false)

	require.Eventually(t, func() bool { return h.smtp.received("ops@example.test") == 1 }, 5*time.Second, 20*time.Millisecond)

	require.NoError(t, h.service.Enqueue(alert(1)))
	time.Sleep(5 * retryDelay)
	require.Equal(t, 1, h.smtp.received("ops@example.test"), "重试与重复入队都不能多发")
}

func TestOnlyFailedRecipientsAreRetriedOnEveryChannel(t *testing.T) {
	channels := emailChannel("ok@example.test", "flaky@example.test")
	channels.Telegram = settingsmessaging.NotificationChannelSetting{Enabled: true, Recipients: []string{"tg-ok", "tg-flaky"}}
	channels.Feishu = settingsmessaging.FeishuNotificationChannelSetting{
		Enabled: true, AppID: "cli_fake", AppSecret: "fake", ReceiveIDType: settingsmessaging.FeishuReceiveIDTypeChatID,
		Recipients: []string{"oc-ok", "oc-flaky"},
	}
	h := newHarness(t, channels, newFlakyChat(map[string]int{"tg-flaky": 2}), newFlakyChat(map[string]int{"oc-flaky": 2}))
	h.smtp.rejectNext("flaky@example.test", 2)
	require.NoError(t, h.service.Enqueue(alert(2)))

	require.Eventually(t, func() bool {
		return h.smtp.received("flaky@example.test") == 1 && h.telegram.received("tg-flaky") == 1 && h.feishu.received("oc-flaky") == 1
	}, 5*time.Second, 20*time.Millisecond)
	time.Sleep(5 * retryDelay)
	require.Equal(t, 1, h.smtp.received("ok@example.test"))
	require.Equal(t, 1, h.telegram.received("tg-ok"))
	require.Equal(t, 1, h.feishu.received("oc-ok"))
	require.Equal(t, []string{"failed", "failed", "success"}, h.logStatuses(t, "tg-flaky"))
}

func TestExhaustedRetriesLeaveFinalFailure(t *testing.T) {
	h := newHarness(t, emailChannel("ops@example.test"), newFlakyChat(nil), newFlakyChat(nil))
	h.smtp.setDown(true)
	require.NoError(t, h.service.Enqueue(alert(3)))

	require.Eventually(t, func() bool {
		statuses := h.logStatuses(t, "ops@example.test")
		return len(statuses) == 6 && statuses[5] == "final_failed"
	}, 10*time.Second, 50*time.Millisecond)
}

func TestDispatchContinuesAfterCrashBeforeDeliveryIsQueued(t *testing.T) {
	for name, input := range map[string]contract.EnqueueInput{
		"single_event":    alert(4),
		"scheduled_check": {EventType: constants.NotificationEventExceptionAlertCheck, BizType: constants.NotificationBizTypeDashboardAlert},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, emailChannel("ops@example.test"), newFlakyChat(nil), newFlakyChat(nil))
			h.queue.crashed = false
			require.NoError(t, h.service.Enqueue(input))
			require.Eventually(t, func() bool { return h.smtp.received("ops@example.test") == 1 }, 5*time.Second, 20*time.Millisecond)

			require.NoError(t, h.service.Enqueue(input))
			time.Sleep(5 * retryDelay)
			require.Equal(t, 1, h.smtp.received("ops@example.test"), "其他任务仍受去重与告警间隔限制")
		})
	}
}

func TestRerunDispatchDoesNotQueueSameDeliveryTwice(t *testing.T) {
	h := newHarness(t, emailChannel("ops@example.test"), newFlakyChat(nil), newFlakyChat(nil))
	payload := queue.NotificationDispatchPayload{EventType: constants.NotificationEventExceptionAlert, BizType: constants.NotificationBizTypeOrder, BizID: 5}
	require.NoError(t, h.service.Dispatch(context.Background(), "task-5", payload))
	require.Eventually(t, func() bool { return h.smtp.received("ops@example.test") == 1 }, 5*time.Second, 20*time.Millisecond)
	require.NoError(t, h.service.Dispatch(context.Background(), "task-5", payload))
	time.Sleep(5 * retryDelay)
	require.Equal(t, 1, h.smtp.received("ops@example.test"))
}
