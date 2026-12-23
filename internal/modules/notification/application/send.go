package application

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/logger"
	"github.com/dujiao-next/internal/modules/notification/application/format"
	"github.com/dujiao-next/internal/modules/notification/contract"
	settingsmessaging "github.com/dujiao-next/internal/modules/settings/schema/messaging"
	"github.com/dujiao-next/internal/queue"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/outboundctx"
)

func detachOutboundRequestContext(parent context.Context) (context.Context, context.CancelFunc) {
	return outboundctx.Detach(parent, outboundctx.DefaultTimeout)
}

// SendTest 测试发送通知
func (s *Service) SendTest(ctx context.Context, input contract.TestSendInput) error {
	if s == nil {
		return contract.ErrSendFailed
	}
	channel := strings.ToLower(strings.TrimSpace(input.Channel))
	target := strings.TrimSpace(input.Target)
	if channel == "" || target == "" {
		return contract.ErrConfigInvalid
	}

	setting, err := s.settingService.GetNotificationCenterSetting()
	if err != nil {
		return err
	}
	scene := strings.ToLower(strings.TrimSpace(input.Scene))
	if scene == "" {
		scene = constants.NotificationEventExceptionAlert
	}
	template := setting.Templates.TemplateByEvent(scene).ResolveLocaleTemplate(format.ResolveLocale(input.Locale, setting.DefaultLocale))
	variables := format.CloneVariables(input.Variables)
	if variables == nil {
		variables = map[string]interface{}{}
	}
	locale := format.ResolveLocale(input.Locale, setting.DefaultLocale)
	format.ApplyTestVariables(variables, format.BuildTestVariables(scene, locale))
	variables["event_type"] = scene
	variables["message"] = format.PickMessage(variables["message"], "test message")
	title := format.RenderTemplate(template.Title, variables)
	body := format.RenderTemplate(template.Body, variables)
	if strings.TrimSpace(body) == "" {
		body = title
	}
	if strings.TrimSpace(title) == "" {
		title = "Notification Test"
	}

	switch channel {
	case constants.NotificationChannelEmail:
		sendErr := contract.ErrSendFailed
		if s.emailService != nil {
			sendErr = s.emailService.SendCustomEmail(target, title, body)
		}
		s.recordSendAttempt(notificationSendAttempt{
			eventType: scene,
			channel:   channel,
			recipient: target,
			locale:    locale,
			title:     title,
			body:      body,
			variables: variables,
			isTest:    true,
			sendErr:   sendErr,
		})
		return sendErr
	case constants.NotificationChannelTelegram:
		sendErr := contract.ErrSendFailed
		gatewayCtx, cancel := detachOutboundRequestContext(ctx)
		defer cancel()
		if s.telegramSender != nil {
			sendErr = s.telegramSender.SendMessage(gatewayCtx, target, format.ComposePlainTextMessage(title, body))
		}
		s.recordSendAttempt(notificationSendAttempt{
			eventType: scene,
			channel:   channel,
			recipient: target,
			locale:    locale,
			title:     title,
			body:      body,
			variables: variables,
			isTest:    true,
			sendErr:   sendErr,
		})
		return sendErr
	case constants.NotificationChannelFeishu:
		sendErr := contract.ErrSendFailed
		gatewayCtx, cancel := detachOutboundRequestContext(ctx)
		defer cancel()
		if s.feishuSender != nil {
			feishu := setting.Channels.Feishu
			sendErr = s.feishuSender.SendMessage(
				gatewayCtx,
				feishu.AppID,
				feishu.AppSecret,
				feishu.ReceiveIDType,
				target,
				format.ComposePlainTextMessage(title, body),
			)
		}
		s.recordSendAttempt(notificationSendAttempt{
			eventType: scene,
			channel:   channel,
			recipient: target,
			locale:    locale,
			title:     title,
			body:      body,
			variables: variables,
			isTest:    true,
			sendErr:   sendErr,
		})
		return sendErr
	default:
		return contract.ErrConfigInvalid
	}
}

func (s *Service) dispatchSingleEvent(ctx context.Context, taskID string, setting settingsmessaging.NotificationCenterSetting, payload queue.NotificationDispatchPayload) error {
	if !payload.Force {
		ok, err := acquireNotificationDedupe(ctx, taskID, setting.DedupeTTLSeconds, payload)
		if err != nil {
			logger.Warnw("notification_dedupe_failed", "event_type", payload.EventType, "error", err)
		}
		if err == nil && !ok {
			return nil
		}
	}

	locale := format.ResolveLocale(payload.Locale, setting.DefaultLocale)
	template := setting.Templates.TemplateByEvent(payload.EventType).ResolveLocaleTemplate(locale)
	variables := format.BuildTemplateVariables(payload)
	title := format.RenderTemplate(template.Title, variables)
	body := format.RenderTemplate(template.Body, variables)
	if strings.TrimSpace(body) == "" {
		body = title
	}
	if strings.TrimSpace(title) == "" {
		title = "Notification"
	}

	channels := []struct {
		name       string
		enabled    bool
		recipients []string
	}{
		{constants.NotificationChannelEmail, setting.Channels.Email.Enabled, setting.Channels.Email.Recipients},
		{constants.NotificationChannelTelegram, setting.Channels.Telegram.Enabled, setting.Channels.Telegram.Recipients},
		{constants.NotificationChannelFeishu, setting.Channels.Feishu.Enabled, setting.Channels.Feishu.Recipients},
	}
	var enqueueErrs []error
	for _, channel := range channels {
		if !channel.enabled {
			continue
		}
		for _, recipient := range channel.recipients {
			delivery := queue.NotificationDeliveryPayload{
				EventType: payload.EventType,
				BizType:   payload.BizType,
				BizID:     payload.BizID,
				Channel:   channel.name,
				Recipient: recipient,
				Locale:    locale,
				Title:     title,
				Body:      body,
				Variables: variables,
			}
			if err := s.queueClient.EnqueueNotificationDelivery(delivery, buildNotificationDeliveryID(taskID, delivery), notificationMaxRetry); err != nil {
				enqueueErrs = append(enqueueErrs, fmt.Errorf("enqueue %s delivery: %w", channel.name, err))
			}
		}
	}
	return errors.Join(enqueueErrs...)
}

// Deliver 向一个收件人投递一次通知。返回错误表示由队列重试；finalAttempt 表示失败后不会再重试。
func (s *Service) Deliver(ctx context.Context, payload queue.NotificationDeliveryPayload, finalAttempt bool) error {
	if s == nil {
		return nil
	}
	attempt := notificationSendAttempt{
		eventType: payload.EventType,
		bizType:   payload.BizType,
		bizID:     payload.BizID,
		channel:   payload.Channel,
		recipient: payload.Recipient,
		locale:    payload.Locale,
		title:     payload.Title,
		body:      payload.Body,
		variables: payload.Variables,
		final:     finalAttempt,
	}
	if finalAttempt {
		// 进程若在最后一次发送中崩溃，队列会直接归档任务而不再回调，所以先落失败记录，有结果后再改写。
		attempt.sendErr = contract.ErrDeliveryInterrupted
		attempt.logID = s.recordSendAttempt(attempt)
	}

	attempt.sendErr = s.sendDelivery(ctx, payload)
	stopped := errors.Is(attempt.sendErr, contract.ErrDeliveryStopped)
	attempt.final = finalAttempt || stopped
	s.recordSendAttempt(attempt)
	if attempt.sendErr == nil {
		return nil
	}
	logger.Warnw("notification_"+payload.Channel+"_send_failed",
		"event_type", payload.EventType,
		"biz_type", payload.BizType,
		"biz_id", payload.BizID,
		"recipient", payload.Recipient,
		"final", attempt.final,
		"error", attempt.sendErr,
	)
	if stopped {
		return nil
	}
	return fmt.Errorf("%w: %w", contract.ErrSendFailed, attempt.sendErr)
}

func (s *Service) sendDelivery(ctx context.Context, payload queue.NotificationDeliveryPayload) error {
	setting, err := s.settingService.GetNotificationCenterSetting()
	if err != nil {
		return err
	}
	if !setting.Scenes.IsSceneEnabled(payload.EventType) {
		return contract.ErrDeliveryStopped
	}
	message := format.ComposePlainTextMessage(payload.Title, payload.Body)
	switch payload.Channel {
	case constants.NotificationChannelEmail:
		channel := setting.Channels.Email
		if !channel.Enabled || !slices.Contains(channel.Recipients, payload.Recipient) {
			return contract.ErrDeliveryStopped
		}
		if s.emailService == nil {
			return contract.ErrSendFailed
		}
		return s.emailService.SendCustomEmail(payload.Recipient, payload.Title, payload.Body)
	case constants.NotificationChannelTelegram:
		channel := setting.Channels.Telegram
		if !channel.Enabled || !slices.Contains(channel.Recipients, payload.Recipient) {
			return contract.ErrDeliveryStopped
		}
		if s.telegramSender == nil {
			return contract.ErrSendFailed
		}
		return s.telegramSender.SendMessage(ctx, payload.Recipient, message)
	case constants.NotificationChannelFeishu:
		channel := setting.Channels.Feishu
		if !channel.Enabled || !slices.Contains(channel.Recipients, payload.Recipient) {
			return contract.ErrDeliveryStopped
		}
		if s.feishuSender == nil {
			return contract.ErrSendFailed
		}
		return s.feishuSender.SendMessage(ctx, channel.AppID, channel.AppSecret, channel.ReceiveIDType, payload.Recipient, message)
	default:
		return contract.ErrConfigInvalid
	}
}

type notificationSendAttempt struct {
	eventType string
	bizType   string
	bizID     uint
	channel   string
	recipient string
	locale    string
	title     string
	body      string
	variables map[string]interface{}
	isTest    bool
	final     bool
	logID     uint
	sendErr   error
}

// recordSendAttempt 记录一次发送结果并返回日志 ID；attempt.logID 非零时改写该条日志而不新增。
func (s *Service) recordSendAttempt(attempt notificationSendAttempt) uint {
	if s == nil || s.logService == nil {
		return 0
	}
	status := notificationLogStatusSuccess
	errMessage := ""
	if attempt.sendErr != nil {
		status = notificationLogStatusFailed
		if attempt.final {
			status = notificationLogStatusFinalFailed
		}
		errMessage = attempt.sendErr.Error()
	}
	logID := attempt.logID
	var err error
	if logID != 0 {
		err = s.logService.UpdateResult(logID, status, errMessage)
	} else {
		logID, err = s.logService.Record(LogRecordInput{
			EventType:    attempt.eventType,
			BizType:      attempt.bizType,
			BizID:        attempt.bizID,
			Channel:      attempt.channel,
			Recipient:    attempt.recipient,
			Locale:       attempt.locale,
			Title:        attempt.title,
			Body:         attempt.body,
			Status:       status,
			ErrorMessage: errMessage,
			IsTest:       attempt.isTest,
			Variables:    notificationVariablesToJSON(attempt.variables),
		})
	}
	if err != nil {
		logger.Warnw("notification_log_record_failed",
			"event_type", attempt.eventType,
			"biz_type", attempt.bizType,
			"biz_id", attempt.bizID,
			"channel", attempt.channel,
			"recipient", attempt.recipient,
			"status", status,
			"error", err,
		)
	}
	return logID
}

func notificationVariablesToJSON(data map[string]interface{}) jsonmap.JSON {
	if len(data) == 0 {
		return jsonmap.JSON{}
	}
	result := make(jsonmap.JSON, len(data))
	for key, value := range data {
		result[key] = value
	}
	return result
}
