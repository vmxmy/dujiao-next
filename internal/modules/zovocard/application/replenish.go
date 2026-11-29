package application

import (
	"context"
	"errors"
	"time"

	"github.com/dujiao-next/internal/cache"
	"github.com/dujiao-next/internal/logger"
	zovocardcontract "github.com/dujiao-next/internal/modules/zovocard/contract"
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
	creds, err := s.credentialsOf(config)
	if err != nil {
		logger.Warnw("zovocard_replenish_credentials_failed", "error", err)
		return
	}
	state, err := s.reconcileStates.Get()
	if err != nil {
		logger.Warnw("zovocard_replenish_load_reconcile_state_failed", "error", err)
		return
	}
	bindings, err := s.bindings.ListAutoReplenish()
	if err != nil {
		logger.Warnw("zovocard_replenish_list_bindings_failed", "error", err)
		return
	}
	gate := &restockGate{state: state, permit: state.Permit(s.now()), rate: config.CheckoutRate(), creds: creds}
	for i := range bindings {
		if err := s.replenishBinding(ctx, &bindings[i], gate); err != nil {
			logger.Warnw("zovocard_replenish_failed", "binding_id", bindings[i].ID, "error", err)
		}
	}
}

func (s *Service) replenishBinding(ctx context.Context, binding *zovocarddomain.Binding, gate *restockGate) error {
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
	count, err = s.clampToHeadroom(ctx, gate, binding, count)
	if err != nil || count == 0 {
		return err
	}
	_, err = s.issue(ctx, binding.ID, count, zovocarddomain.JobTriggerAuto, 0)
	return err
}

// restockGate 是一轮自动补货共用的对账结论。它只拦新发码：未完成任务的重试不产生新负债，不受它限制。
type restockGate struct {
	state  *zovocarddomain.ReconcileState
	permit zovocarddomain.RestockPermit
	rate   zovocarddomain.CheckoutRate
	creds  zovocardcontract.Credentials

	issueCosts map[string]zovocarddomain.UMinor
	costsErr   error
}

// clampToHeadroom 把补货张数压到余量以内：余量 = 快照时的可用余额 - 全部负债 - 快照之后已发码的成本。
// 对账没有放行、成本未知或余量不足时返回 0。
func (s *Service) clampToHeadroom(ctx context.Context, gate *restockGate, binding *zovocarddomain.Binding, count int) (int, error) {
	if !gate.permit.Allowed {
		logger.Infow("zovocard_replenish_paused", "binding_id", binding.ID, "reason", gate.permit.Reason)
		return 0, nil
	}
	costs, err := s.newIssueCosts(ctx, gate)
	if err != nil {
		return 0, err
	}
	perCode, ok := costs[binding.Plan]
	if !ok {
		logger.Infow("zovocard_replenish_cost_unknown", "binding_id", binding.ID, "plan", binding.Plan)
		return 0, nil
	}
	issuedSince, err := s.jobs.SumIssueRequestedByPlanSince(*gate.state.SucceededAt)
	if err != nil {
		return 0, err
	}
	var pending zovocarddomain.UMinor
	for plan, requested := range issuedSince {
		cost, ok := costs[plan]
		if !ok {
			logger.Infow("zovocard_replenish_pending_cost_unknown", "binding_id", binding.ID, "plan", plan)
			return 0, nil
		}
		pending += cost * zovocarddomain.UMinor(requested)
	}
	allowed := zovocarddomain.IssuableWithin(gate.state.Headroom(pending), perCode)
	if allowed < count {
		logger.Infow("zovocard_replenish_clamped", "binding_id", binding.ID, "wanted", count, "allowed", allowed)
	}
	return min(count, allowed), nil
}

// newIssueCosts 读一次套餐目录，给出每个套餐新发一张码的总成本：兑换成本 + 发码服务费。
// 兑换成本折不出 U 的套餐不在结果里。
func (s *Service) newIssueCosts(ctx context.Context, gate *restockGate) (map[string]zovocarddomain.UMinor, error) {
	if gate.issueCosts != nil || gate.costsErr != nil {
		return gate.issueCosts, gate.costsErr
	}
	queryCtx, cancel := context.WithTimeout(ctx, providerQueryTimeout)
	defer cancel()
	catalog, err := s.provider.ListPlans(queryCtx, gate.creds)
	if err != nil {
		gate.costsErr = wrapQueryError(err)
		return nil, gate.costsErr
	}
	gate.issueCosts = make(map[string]zovocarddomain.UMinor, len(catalog.Plans))
	for _, plan := range catalog.Plans {
		redemption, ok := gate.rate.CostOf(zovocarddomain.CheckoutPrice{Currency: plan.CheckoutCurrency, AmountMinor: plan.CheckoutAmountMinor})
		if ok {
			gate.issueCosts[plan.Key] = redemption + zovocarddomain.UMinor(plan.ServiceFeeUSDMinor)
		}
	}
	return gate.issueCosts, nil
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
