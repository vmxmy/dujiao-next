package application

import (
	"context"
	"errors"
	"time"

	"github.com/dujiao-next/internal/cache"
	"github.com/dujiao-next/internal/logger"
	zovocarddomain "github.com/dujiao-next/internal/modules/zovocard/domain"
)

const (
	replenishPeriodLockKey = "zovocard:replenish_period"
	replenishPeriodLockTTL = 4 * time.Minute
	// stalePendingAfter 之后仍是 pending 的任务视为进程中途退出。
	stalePendingAfter = 15 * time.Minute
	// failureBackoff 内不再为最近一次自动发码失败的绑定重试，避免余额不足时每轮都打卡台。
	failureBackoff = 30 * time.Minute
	issueWindow    = 24 * time.Hour
)

// RunAutoReplenish 由 worker 周期调用：为低于阈值的绑定自动发码补到目标库存。
// 每个 worker 进程都注册了该任务，用周期锁保证同一周期只有一个进程执行。
func (s *Service) RunAutoReplenish(ctx context.Context) {
	if claimed, err := cache.SetNX(ctx, replenishPeriodLockKey, "1", replenishPeriodLockTTL); err == nil && !claimed {
		return
	}
	config, err := s.configs.Get()
	if err != nil {
		logger.Warnw("zovocard_replenish_load_config_failed", "error", err)
		return
	}
	if !config.HasAPIKey() {
		return
	}
	bindings, err := s.bindings.ListAutoReplenish()
	if err != nil {
		logger.Warnw("zovocard_replenish_list_bindings_failed", "error", err)
		return
	}
	for i := range bindings {
		if err := s.replenishBinding(ctx, &bindings[i]); err != nil {
			logger.Warnw("zovocard_replenish_failed", "binding_id", bindings[i].ID, "error", err)
		}
	}
}

func (s *Service) replenishBinding(ctx context.Context, binding *zovocarddomain.Binding) error {
	open, err := s.jobs.FindOpenByBinding(binding.ID)
	if err != nil {
		return err
	}
	if open != nil {
		return s.resolveOpenJob(ctx, open)
	}
	latest, err := s.jobs.LatestAutoByBinding(binding.ID)
	if err != nil {
		return err
	}
	if latest != nil && latest.Status == zovocarddomain.JobStatusFailed && s.now().Sub(latest.UpdatedAt) < failureBackoff {
		return nil
	}
	available, err := s.inventory.CountAvailable(binding.ProductID, binding.SKUID)
	if err != nil {
		return err
	}
	issued, err := s.jobs.SumIssueRequestedSince(binding.ID, s.now().Add(-issueWindow))
	if err != nil {
		return err
	}
	count := binding.ReplenishCount(available, issued)
	if count == 0 {
		return nil
	}
	_, err = s.issue(ctx, binding.ID, count, zovocarddomain.JobTriggerAuto, 0)
	return err
}

// resolveOpenJob 推进未完成任务：结果不明的发码用原键重试；长时间 pending 的任务先转成结果不明或失败。
func (s *Service) resolveOpenJob(ctx context.Context, job *zovocarddomain.Job) error {
	if job.Retryable() {
		_, err := s.RetryJob(ctx, job.ID)
		return err
	}
	s.expireStalePending(job)
	return nil
}

var errStaleJob = errors.New("import job interrupted before completion")
