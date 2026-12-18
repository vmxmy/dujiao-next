package application

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/dujiao-next/internal/logger"
	cardsecretdomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
	zovocardcontract "github.com/dujiao-next/internal/modules/zovocard/contract"
	zovocarddomain "github.com/dujiao-next/internal/modules/zovocard/domain"
)

// DisableStock 先在独角下架这个 SKU 最近入库的在售卡台码，再到卡台停用它们，顺序固定，买家买不到已停用的码。
// 返回 error 表示库存没有改动；返回 result 表示已经走到下架之后，结论看 Outcome。
func (s *Service) DisableStock(ctx context.Context, input DisableInput) (*DisableResult, error) {
	if input.Count < 1 || input.Count > zovocarddomain.MaxDisablePerRequest {
		return nil, zovocardcontract.ErrCountInvalid
	}
	creds, binding, err := s.prepare(input.BindingID)
	if err != nil {
		return nil, err
	}
	release, err := s.lockBinding(ctx, binding.ID)
	if err != nil {
		return nil, err
	}
	defer release()

	result := &DisableResult{Requested: input.Count, NotDisabledIDs: []int64{}, Outcome: DisableOutcomeNone}
	picked, err := s.newestHeld(binding, input.Count)
	if err != nil {
		return nil, err
	}
	if len(picked) == 0 {
		return result, nil
	}
	// 换过 API Key 时卡台看不到旧码：此时下架会让库存搁浅，「同步已有码」也导不回来，所以先确认卡台看得见。
	// picked 从新到旧排列，旧 Key 的码只会落在最旧的一端，所以查最新和最旧两张。
	for _, code := range slices.Compact([]zovocarddomain.HeldCode{picked[0], picked[len(picked)-1]}) {
		cdk, err := s.findCDK(ctx, creds, code.ProviderCDKID)
		if err != nil {
			return nil, wrapQueryError(err)
		}
		if cdk == nil {
			return nil, zovocardcontract.ErrCDKNotVisible
		}
	}

	withdrawn, err := s.withdrawHeld(picked, s.now())
	if err != nil {
		return nil, err
	}
	if len(withdrawn) == 0 {
		return result, nil
	}
	result.Withdrawn = len(withdrawn)

	// 与 HTTP 请求解绑：码已下架，浏览器断开不能让停用请求半途中断。
	callCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), providerQueryTimeout)
	defer cancel()
	confirmed, err := s.provider.DisableCDKs(callCtx, creds, withdrawn)
	disabled := applyDisableAnswer(result, withdrawn, confirmed, err)
	if len(disabled) > 0 {
		s.markDisabled(binding.ID, disabled)
	}
	logger.Infow("zovocard_stock_disabled",
		"binding_id", binding.ID,
		"admin_id", input.AdminID,
		"requested", result.Requested,
		"withdrawn", result.Withdrawn,
		"disabled", result.Disabled,
		"not_disabled", len(result.NotDisabledIDs),
		"outcome", result.Outcome,
		"provider_error", err,
	)
	return result, nil
}

// newestHeld 按卡密 ID 从大到小取本绑定 SKU 的在售卡台码；下单占用从小到大取，从另一头取少撞车。
func (s *Service) newestHeld(binding *zovocarddomain.Binding, count int) ([]zovocarddomain.HeldCode, error) {
	held, _, err := s.loadHeld(func(secret cardsecretdomain.Secret) bool {
		return secret.ProductID == binding.ProductID && secret.SKUID == binding.SKUID
	})
	if err != nil {
		return nil, err
	}
	picked := held[max(len(held)-count, 0):]
	slices.Reverse(picked)
	return picked, nil
}

// withdrawHeld 在事务内下架选中的码，返回实际下架的卡台 CDK ID（升序）；选中后被订单占用的码不在其中。
func (s *Service) withdrawHeld(picked []zovocarddomain.HeldCode, at time.Time) ([]int64, error) {
	secretIDs := make([]uint, 0, len(picked))
	providerIDs := make(map[uint]int64, len(picked))
	for _, code := range picked {
		secretIDs = append(secretIDs, code.CardSecretID)
		providerIDs[code.CardSecretID] = code.ProviderCDKID
	}
	var done []uint
	err := s.transactions.WithinTransaction(func(tx zovocardcontract.TransactionRepositories) error {
		var err error
		done, err = tx.CardSecrets.WithdrawAvailable(secretIDs, at)
		return err
	})
	if err != nil {
		return nil, err
	}
	withdrawn := make([]int64, 0, len(done))
	for _, id := range done {
		withdrawn = append(withdrawn, providerIDs[id])
	}
	slices.Sort(withdrawn)
	return withdrawn, nil
}

// applyDisableAnswer 按停用调用的结果填写 result，返回要写失效标记的 ID。
// 只信卡台返回的 disabled 与本次下架 ID 的交集；拒绝与结果不明都不写标记，留给「同步已有码」导回。
func applyDisableAnswer(result *DisableResult, withdrawn, confirmed []int64, callErr error) []int64 {
	var providerErr *zovocardcontract.ProviderError
	switch {
	case callErr == nil:
		result.Outcome = DisableOutcomeAnswered
	case errors.As(callErr, &providerErr) && !providerErr.Uncertain:
		result.Outcome = DisableOutcomeRejected
		result.ProviderMessage = providerErr.Message
	default:
		result.Outcome = DisableOutcomeUncertain
	}
	disabled := make([]int64, 0, len(withdrawn))
	for _, id := range withdrawn {
		if slices.Contains(confirmed, id) {
			disabled = append(disabled, id)
		} else {
			result.NotDisabledIDs = append(result.NotDisabledIDs, id)
		}
	}
	result.Disabled = len(disabled)
	return disabled
}

// markDisabled 落下与「对账发现卡台已停用」相同的失效标记；失败只记日志，码已下架且已在卡台停用。
func (s *Service) markDisabled(bindingID uint, ids []int64) {
	marks := make([]zovocardcontract.DeadMark, 0, len(ids))
	for _, id := range ids {
		marks = append(marks, zovocardcontract.DeadMark{ProviderCDKID: id, Status: cdkStatusDisabled, Withdrawn: true})
	}
	err := s.transactions.WithinTransaction(func(tx zovocardcontract.TransactionRepositories) error {
		return tx.ImportedCDKs.MarkDead(marks, s.now())
	})
	if err != nil {
		logger.Errorw("zovocard_disable_mark_failed", "binding_id", bindingID, "count", len(marks), "error", err)
	}
}
