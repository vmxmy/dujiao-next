package application

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/dujiao-next/internal/cache"
	"github.com/dujiao-next/internal/logger"
	cardsecretdomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
	zovocardcontract "github.com/dujiao-next/internal/modules/zovocard/contract"
	zovocarddomain "github.com/dujiao-next/internal/modules/zovocard/domain"
)

const (
	reconcilePeriodLockKey = "zovocard:reconcile_period"
	reconcilePeriodLockTTL = 8 * time.Minute
	reconcileRunLockKey    = "zovocard:reconcile_run"
	reconcileRunLockTTL    = 10 * time.Minute
	reconcileTimeout       = 9 * time.Minute
	recentDeadLimit        = 50
)

const verdictNotAssessed = "unknown:not_assessed"

// RunReconcile 由 worker 周期调用（@every 10m）；周期锁保证多个 worker 同一周期只跑一次，错误只记日志。
func (s *Service) RunReconcile(ctx context.Context) {
	if claimed, err := cache.SetNX(ctx, reconcilePeriodLockKey, "1", reconcilePeriodLockTTL); err == nil && !claimed {
		return
	}
	err := s.reconcile(ctx)
	if err != nil && !errors.Is(err, zovocardcontract.ErrReconcileInProgress) && !errors.Is(err, zovocardcontract.ErrNotConfigured) {
		logger.Warnw("zovocard_reconcile_failed", "error", err)
	}
}

// ReconcileNow 是后台「立即对账」；已有运行在进行时返回 ErrReconcileInProgress。
// 卡台侧的失败记录在对账状态里，不作为错误返回。
func (s *Service) ReconcileNow(ctx context.Context) (*ReconcileView, error) {
	if err := s.reconcile(ctx); err != nil {
		return nil, err
	}
	return s.GetReconcile()
}

// GetReconcile 只读库，不访问卡台。
func (s *Service) GetReconcile() (*ReconcileView, error) {
	state, err := s.reconcileStates.Get()
	if err != nil {
		return nil, err
	}
	dead, err := s.importedCDKs.ListDead(nil, recentDeadLimit)
	if err != nil {
		return nil, err
	}
	now := s.now()
	view := &ReconcileView{
		RestockPermit: state.Permit(now),
		Stale:         state != nil && state.IsStale(now),
		DeadCodes:     make([]DeadCodeView, 0, len(dead)),
	}
	if state != nil {
		if state.Plans == nil {
			state.Plans = []zovocarddomain.PlanLiability{}
		}
		view.State = state
	}
	for _, record := range dead {
		view.DeadCodes = append(view.DeadCodes, DeadCodeView{
			ProviderCDKID: record.ProviderCDKID,
			Plan:          record.Plan,
			ProductID:     record.ProductID,
			SKUID:         record.SKUID,
			CardSecretID:  record.CardSecretID,
			DeadStatus:    record.DeadStatus,
			DeadAt:        record.DeadAt,
			Withdrawn:     record.Withdrawn,
		})
	}
	return view, nil
}

// reconcile 做一次完整对账并保存结果。所有卡台 HTTP 调用与配置读取都在事务之外。
func (s *Service) reconcile(ctx context.Context) error {
	release, err := s.lockReconcile(ctx)
	if err != nil {
		return err
	}
	defer release()

	config, err := s.configs.Get()
	if err != nil {
		return err
	}
	creds, err := s.credentialsOf(config)
	if err != nil {
		return err
	}
	prev, err := s.reconcileStates.Get()
	if err != nil {
		return err
	}

	now := s.now()
	next := initialReconcileState()
	if prev != nil {
		next = *prev
	}
	next.LastRunAt = &now

	runCtx, cancel := context.WithTimeout(ctx, reconcileTimeout)
	defer cancel()
	if err := s.refresh(runCtx, creds, config.CheckoutRate(), &next, now); err != nil {
		next.LastError = truncate(err.Error(), maxErrorMessageLen)
		next.FailStreak++
		logger.Warnw("zovocard_reconcile_run_failed", "error", err, "fail_streak", next.FailStreak)
	} else {
		next.LastError = ""
		next.FailStreak = 0
	}
	s.notify(prev, &next, now)
	return s.reconcileStates.Save(&next)
}

func initialReconcileState() zovocarddomain.ReconcileState {
	return zovocarddomain.ReconcileState{Solvency: zovocarddomain.SolvencyUnknown, VerdictReason: verdictNotAssessed}
}

// refresh 把本轮结果写进 next。扫描不完整或出错时在改动 next 之前返回，状态保持上一轮的结论；
// 核对余额失败时保留上一轮的偿付结论和 SucceededAt，补货许可随时间过期。
func (s *Service) refresh(ctx context.Context, creds zovocardcontract.Credentials, rate zovocarddomain.CheckoutRate, next *zovocarddomain.ReconcileState, now time.Time) error {
	snapshot, err := s.scanUnused(ctx, creds)
	if err != nil {
		return fmt.Errorf("scan unused cdks: %w", err)
	}
	held, unlinked, err := s.loadHeld(func(cardsecretdomain.Secret) bool { return true })
	if err != nil {
		return fmt.Errorf("load held stock: %w", err)
	}

	candidates := make([]zovocarddomain.HeldCode, 0)
	for _, code := range held {
		if _, unused := snapshot[code.ProviderCDKID]; !unused {
			candidates = append(candidates, code)
		}
	}
	confirmed := s.confirm(ctx, creds, candidates, next.ConfirmCursor)
	withdrawn, soldDead, err := s.withdraw(confirmed.dead, now)
	if err != nil {
		return fmt.Errorf("withdraw dead codes: %w", err)
	}

	unusedIDs := make([]int64, 0, len(snapshot))
	for id := range snapshot {
		unusedIDs = append(unusedIDs, id)
	}
	imported, err := s.importedAmong(unusedIDs)
	if err != nil {
		return fmt.Errorf("load imported cdks: %w", err)
	}
	records := make([]zovocarddomain.ImportedCDK, 0, len(imported))
	for _, record := range imported {
		records = append(records, record)
	}
	secrets, err := loadSecrets(s.secrets, linkedSecretIDs(records))
	if err != nil {
		return fmt.Errorf("load imported secrets: %w", err)
	}
	stock := make(map[string]zovocarddomain.PlanStock)
	soldUnredeemed := 0
	for id, plan := range snapshot {
		entry := stock[plan]
		entry.Unused++
		if record, ok := imported[id]; ok {
			entry.ImportedUnused++
			if zovocarddomain.SoldUnredeemed(secretRow(secrets, record.CardSecretID)) {
				soldUnredeemed++
			}
		}
		stock[plan] = entry
	}

	next.HeldCount = len(held)
	next.UnlinkedCount = unlinked
	next.MissingCount = confirmed.missing
	next.UnverifiedCount = confirmed.unverified
	next.WithdrawnCount = withdrawn
	next.SoldDeadCount = soldDead
	next.SoldUnredeemedCount = soldUnredeemed
	next.ConfirmCursor = confirmed.cursor

	solvency, err := s.assess(ctx, creds, rate, stock)
	if err != nil {
		return fmt.Errorf("assess solvency: %w", err)
	}
	next.Solvency = solvency.Status
	next.VerdictReason = solvency.Reason()
	next.SpendableMinor = solvency.Spendable
	next.LiabilityMinor = solvency.Liability
	next.Plans = solvency.Plans
	next.SucceededAt = &now
	return nil
}

func (s *Service) lockReconcile(ctx context.Context) (func(), error) {
	acquired, err := cache.SetNX(ctx, reconcileRunLockKey, "1", reconcileRunLockTTL)
	if err != nil {
		return nil, fmt.Errorf("lock zovocard reconcile: %w", err)
	}
	if !acquired {
		return nil, zovocardcontract.ErrReconcileInProgress
	}
	return func() {
		if err := cache.Del(context.WithoutCancel(ctx), reconcileRunLockKey); err != nil {
			logger.Warnw("zovocard_reconcile_unlock_failed", "error", err)
		}
	}, nil
}

// notify 发送本轮告警并推进簿记；发送失败不推进，下一轮重发（至少一次）。
func (s *Service) notify(prev *zovocarddomain.ReconcileState, next *zovocarddomain.ReconcileState, now time.Time) {
	if s.notifier == nil {
		return
	}
	s.notifyDeadCodes(next)
	for _, kind := range zovocarddomain.DueConditionAlerts(prev, *next, now) {
		if err := s.notifier.Notify(zovocardcontract.Alert{Kind: kind, State: *next}); err != nil {
			logger.Warnw("zovocard_reconcile_alert_failed", "kind", kind, "error", err)
			continue
		}
		sentAt := now
		switch kind {
		case zovocarddomain.AlertShortfall:
			next.ShortfallAlertedAt = &sentAt
		case zovocarddomain.AlertAttention:
			next.AttentionAlertedAt = &sentAt
		}
	}
}

// notifyDeadCodes 失效码是事件：每张码只通知一次，用 dead_at 水位线记录已通知到哪里。
func (s *Service) notifyDeadCodes(next *zovocarddomain.ReconcileState) {
	dead, err := s.importedCDKs.ListDead(next.DeadNotifiedThrough, recentDeadLimit)
	if err != nil {
		logger.Warnw("zovocard_reconcile_list_dead_failed", "error", err)
		return
	}
	if len(dead) == 0 {
		return
	}
	if err := s.notifier.Notify(zovocardcontract.Alert{Kind: zovocarddomain.AlertDeadCodes, Dead: dead, State: *next}); err != nil {
		logger.Warnw("zovocard_reconcile_alert_failed", "kind", zovocarddomain.AlertDeadCodes, "error", err)
		return
	}
	through := *dead[0].DeadAt
	next.DeadNotifiedThrough = &through
}
