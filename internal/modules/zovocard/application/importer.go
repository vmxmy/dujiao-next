package application

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dujiao-next/internal/cache"
	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/logger"
	cardsecretdomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
	zovocardcontract "github.com/dujiao-next/internal/modules/zovocard/contract"
	zovocarddomain "github.com/dujiao-next/internal/modules/zovocard/domain"
)

const (
	cdkStatusUnused    = "unused"
	cdkStatusDisabled  = "disabled"
	syncPageSize       = 100
	syncMaxPages       = 50
	maxSyncLimit       = 1000
	bindingLockTTL     = 5 * time.Minute
	maxErrorMessageLen = 500
)

// SyncExisting 把卡台上已有的 unused 码导入 SKU 库存；不产生发码费用。
func (s *Service) SyncExisting(ctx context.Context, input SyncInput) (*zovocarddomain.Job, error) {
	if input.Limit < 1 || input.Limit > maxSyncLimit {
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
	if err := s.ensureNoOpenJob(binding.ID); err != nil {
		return nil, err
	}

	job := newJob(binding, zovocarddomain.JobKindSync, zovocarddomain.JobTriggerManual, input.AdminID)
	job.Requested = input.Limit
	if err := s.jobs.Create(job); err != nil {
		return nil, err
	}

	queryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), providerIssueTimeout)
	defer cancel()
	codes, prefixOnly, err := s.collectUnused(queryCtx, creds, binding, input.Limit)
	if err != nil {
		return s.finishWithError(job, zovocarddomain.JobStatusFailed, err), wrapQueryError(err)
	}
	persisted, err := s.persist(job, codes, prefixOnly)
	if err != nil {
		return s.finishWithError(job, zovocarddomain.JobStatusFailed, err), errors.Join(zovocardcontract.ErrPersistFailed, err)
	}
	return persisted, nil
}

// IssueNew 向卡台按数量发码（每张收服务费）并导入 SKU 库存。
func (s *Service) IssueNew(ctx context.Context, input IssueInput) (*zovocarddomain.Job, error) {
	return s.issue(ctx, input.BindingID, input.Count, zovocarddomain.JobTriggerManual, input.AdminID)
}

// RetryJob 用原幂等键重试结果不明的发码任务，卡台保证同一键不会重复发码扣费。
func (s *Service) RetryJob(ctx context.Context, jobID uint) (*zovocarddomain.Job, error) {
	job, err := s.jobs.GetByID(jobID)
	if err != nil {
		return nil, err
	}
	if job == nil {
		return nil, zovocardcontract.ErrJobNotFound
	}
	if !job.Retryable() {
		return nil, zovocardcontract.ErrJobNotRetryable
	}
	creds, err := s.credentials()
	if err != nil {
		return nil, err
	}
	release, err := s.lockBinding(ctx, job.BindingID)
	if err != nil {
		return nil, err
	}
	defer release()
	return s.executeIssue(ctx, creds, job)
}

func (s *Service) issue(ctx context.Context, bindingID uint, count int, trigger string, adminID uint) (*zovocarddomain.Job, error) {
	if count < 1 || count > zovocarddomain.MaxIssuePerRequest {
		return nil, zovocardcontract.ErrCountInvalid
	}
	creds, binding, err := s.prepare(bindingID)
	if err != nil {
		return nil, err
	}
	release, err := s.lockBinding(ctx, binding.ID)
	if err != nil {
		return nil, err
	}
	defer release()
	if err := s.ensureNoOpenJob(binding.ID); err != nil {
		return nil, err
	}

	key, err := newIdempotencyKey()
	if err != nil {
		return nil, err
	}
	job := newJob(binding, zovocarddomain.JobKindIssue, trigger, adminID)
	job.IdempotencyKey = &key
	job.Requested = count
	// 先落库幂等键再调用卡台：进程中途退出时，后续仍能用同一个键找回这次发码。
	if err := s.jobs.Create(job); err != nil {
		return nil, err
	}
	return s.executeIssue(ctx, creds, job)
}

func (s *Service) executeIssue(ctx context.Context, creds zovocardcontract.Credentials, job *zovocarddomain.Job) (*zovocarddomain.Job, error) {
	// 与 HTTP 请求解绑：浏览器断开不能中断已发出的扣费请求。
	callCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), providerIssueTimeout)
	defer cancel()
	issued, err := s.provider.IssueCDKs(callCtx, creds, zovocardcontract.IssueRequest{
		Plan:           job.Plan,
		Count:          job.Requested,
		PaymentCountry: job.PaymentCountry,
	}, *job.IdempotencyKey)
	if err != nil {
		wrapped := wrapProviderError(err)
		// 只有卡台明确拒绝才算失败；其余错误都可能已扣费，按结果不明处理。
		status := zovocarddomain.JobStatusUncertain
		if errors.Is(wrapped, zovocardcontract.ErrProviderRejected) {
			status = zovocarddomain.JobStatusFailed
		}
		return s.finishWithError(job, status, err), wrapped
	}
	codes, prefixOnly := splitStorable(issued)
	persisted, err := s.persist(job, codes, prefixOnly)
	if err != nil {
		// 卡台已发码扣费但入库失败：保持「结果不明」，重试会用同一个键取回同一批码。
		return s.finishWithError(job, zovocarddomain.JobStatusUncertain, err), errors.Join(zovocardcontract.ErrPersistFailed, err)
	}
	return persisted, nil
}

// collectUnused 翻页读取卡台 unused 码，跳过已入库和地区不符的码，最多收集 limit 张。
func (s *Service) collectUnused(ctx context.Context, creds zovocardcontract.Credentials, binding *zovocarddomain.Binding, limit int) ([]zovocardcontract.CDK, int, error) {
	collected := make([]zovocardcontract.CDK, 0, limit)
	prefixOnly := 0
	for page := 1; page <= syncMaxPages && len(collected) < limit; page++ {
		result, err := s.provider.ListCDKs(ctx, creds, zovocardcontract.ListCDKsQuery{
			Page:     page,
			PageSize: syncPageSize,
			Status:   cdkStatusUnused,
			Plan:     binding.Plan,
		})
		if err != nil {
			return nil, 0, err
		}
		matching := make([]zovocardcontract.CDK, 0, len(result.Items))
		for _, cdk := range result.Items {
			if binding.PaymentCountry != "" && !strings.EqualFold(cdk.PaymentCountry, binding.PaymentCountry) {
				continue
			}
			matching = append(matching, cdk)
		}
		storable, skipped := splitStorable(matching)
		prefixOnly += skipped
		plan, err := planImport(s.importedCDKs, s.secrets, storable)
		if err != nil {
			return nil, 0, err
		}
		importable := plan.all()
		collected = append(collected, importable[:min(len(importable), limit-len(collected))]...)
		if len(result.Items) < syncPageSize || (result.Total > 0 && page*syncPageSize >= result.Total) {
			break
		}
	}
	return collected, prefixOnly, nil
}

// persist 在一个事务内写卡密批次、卡密、导入记录并把任务标记为成功。
func (s *Service) persist(job *zovocarddomain.Job, codes []zovocardcontract.CDK, prefixOnly int) (*zovocarddomain.Job, error) {
	now := s.now()
	updated := *job
	err := s.transactions.WithinTransaction(func(tx zovocardcontract.TransactionRepositories) error {
		plan, err := planImport(tx.ImportedCDKs, tx.CardSecrets, codes)
		if err != nil {
			return err
		}
		importable := plan.all()
		updated.Imported = len(importable)
		updated.Skipped = prefixOnly + len(codes) - len(importable)
		updated.FeeMinor = 0
		updated.CardSecretBatchID = nil
		if len(importable) > 0 {
			batchID, err := writeInventory(tx, &updated, plan, now)
			if err != nil {
				return err
			}
			updated.CardSecretBatchID = &batchID
			for _, cdk := range importable {
				updated.FeeMinor += cdk.FeeMinor
			}
		}
		updated.Status = zovocarddomain.JobStatusSucceeded
		updated.ErrorMessage = ""
		updated.FinishedAt = &now
		return tx.Jobs.Update(&updated)
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

func writeInventory(tx zovocardcontract.TransactionRepositories, job *zovocarddomain.Job, plan importPlan, now time.Time) (uint, error) {
	codes := plan.all()
	batch := &cardsecretdomain.Batch{
		ProductID:  job.ProductID,
		SKUID:      job.SKUID,
		BatchNo:    fmt.Sprintf("ZOVO-%d-%s", job.ID, now.Format("20060102150405")),
		Source:     constants.CardSecretSourceZovoCard,
		TotalCount: len(codes),
		Note:       fmt.Sprintf("zovocard plan=%s job=%d kind=%s", job.Plan, job.ID, job.Kind),
		CreatedBy:  job.AdminID,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	if err := tx.CardSecretBatches.Create(batch); err != nil {
		return 0, fmt.Errorf("create card secret batch: %w", err)
	}
	secrets := make([]cardsecretdomain.Secret, 0, len(codes))
	for _, cdk := range codes {
		secrets = append(secrets, cardsecretdomain.Secret{
			ProductID: job.ProductID,
			SKUID:     job.SKUID,
			BatchID:   &batch.ID,
			Secret:    cdk.Code,
			Status:    cardsecretdomain.StatusAvailable,
			CreatedAt: now,
			UpdatedAt: now,
		})
	}
	if err := tx.CardSecrets.CreateBatch(secrets); err != nil {
		return 0, fmt.Errorf("create card secrets: %w", err)
	}
	records := make([]zovocarddomain.ImportedCDK, 0, len(codes))
	for i, cdk := range codes {
		// 对账靠 CardSecretID 把卡台码和库存逐张对上；GORM 插入后回填的 ID 为 0 时不能留下无法对账的记录。
		if secrets[i].ID == 0 {
			return 0, errors.New("card secret id missing after insert")
		}
		plan := cdk.Plan
		if plan == "" {
			plan = job.Plan
		}
		records = append(records, zovocarddomain.ImportedCDK{
			ProviderCDKID:     cdk.ID,
			JobID:             job.ID,
			BindingID:         job.BindingID,
			ProductID:         job.ProductID,
			SKUID:             job.SKUID,
			CardSecretBatchID: batch.ID,
			CardSecretID:      secrets[i].ID,
			Plan:              plan,
			FeeMinor:          cdk.FeeMinor,
			CreatedAt:         now,
		})
	}
	if err := tx.ImportedCDKs.CreateBatch(records[:len(plan.fresh)]); err != nil {
		return 0, fmt.Errorf("record imported cdks: %w", err)
	}
	if err := tx.ImportedCDKs.Relink(records[len(plan.fresh):]); err != nil {
		return 0, fmt.Errorf("relink imported cdks: %w", err)
	}
	return batch.ID, nil
}

// importPlan 是一批卡台码相对已导入记录的归类。
// fresh 从未导入；relink 已有导入记录，但对应卡密被删除且从未卖出，卡台上仍是 unused；其余不再导入。
type importPlan struct {
	fresh  []zovocardcontract.CDK
	relink []zovocardcontract.CDK
}

// all 先列 fresh 再列 relink，writeInventory 依赖这个顺序切分记录。
func (p importPlan) all() []zovocardcontract.CDK {
	return append(append(make([]zovocardcontract.CDK, 0, len(p.fresh)+len(p.relink)), p.fresh...), p.relink...)
}

func planImport(imported zovocardcontract.ImportedCDKRepository, secrets zovocardcontract.SecretStateReader, codes []zovocardcontract.CDK) (importPlan, error) {
	if len(codes) == 0 {
		return importPlan{}, nil
	}
	ids := make([]int64, 0, len(codes))
	for _, cdk := range codes {
		ids = append(ids, cdk.ID)
	}
	records, err := imported.ListByProviderIDs(ids)
	if err != nil {
		return importPlan{}, err
	}
	existing := make(map[int64]zovocarddomain.ImportedCDK, len(records))
	for _, record := range records {
		existing[record.ProviderCDKID] = record
	}
	rows, err := loadSecrets(secrets, linkedSecretIDs(records))
	if err != nil {
		return importPlan{}, err
	}

	var plan importPlan
	seen := make(map[int64]bool, len(codes))
	for _, cdk := range codes {
		if seen[cdk.ID] {
			continue
		}
		seen[cdk.ID] = true
		record, known := existing[cdk.ID]
		switch {
		case !known:
			plan.fresh = append(plan.fresh, cdk)
		case record.Released(secretRow(rows, record.CardSecretID)):
			plan.relink = append(plan.relink, cdk)
		}
	}
	return plan, nil
}

// splitStorable 只保留带完整码和卡台 ID 的记录；只有前缀的码无法兑换，不能入库。
func splitStorable(codes []zovocardcontract.CDK) ([]zovocardcontract.CDK, int) {
	storable := make([]zovocardcontract.CDK, 0, len(codes))
	for _, cdk := range codes {
		code := strings.TrimSpace(cdk.Code)
		if cdk.ID <= 0 || code == "" {
			continue
		}
		cdk.Code = code
		storable = append(storable, cdk)
	}
	return storable, len(codes) - len(storable)
}

func (s *Service) prepare(bindingID uint) (zovocardcontract.Credentials, *zovocarddomain.Binding, error) {
	creds, err := s.credentials()
	if err != nil {
		return creds, nil, err
	}
	binding, err := s.bindings.GetByID(bindingID)
	if err != nil {
		return creds, nil, err
	}
	if binding == nil {
		return creds, nil, zovocardcontract.ErrBindingNotFound
	}
	if err := s.validateTarget(binding.ProductID, binding.SKUID); err != nil {
		return creds, nil, err
	}
	return creds, binding, nil
}

// ensureNoOpenJob 拒绝在未完成任务上叠加导入；进程中途退出留下的 pending 任务先转为结果不明或失败。
func (s *Service) ensureNoOpenJob(bindingID uint) error {
	open, err := s.jobs.FindOpenByBinding(bindingID)
	if err != nil {
		return err
	}
	if open == nil {
		return nil
	}
	if resolved := s.expireStalePending(open); resolved != nil && !resolved.IsOpen() {
		return nil
	}
	return zovocardcontract.ErrJobInProgress
}

// expireStalePending 把超时的 pending 任务收尾；发码任务可能已扣费，只能转为结果不明。返回 nil 表示无需处理。
func (s *Service) expireStalePending(job *zovocarddomain.Job) *zovocarddomain.Job {
	if job.Status != zovocarddomain.JobStatusPending || s.now().Sub(job.UpdatedAt) < stalePendingAfter {
		return nil
	}
	status := zovocarddomain.JobStatusFailed
	if job.Kind == zovocarddomain.JobKindIssue {
		status = zovocarddomain.JobStatusUncertain
	}
	return s.finishWithError(job, status, errStaleJob)
}

// lockBinding 保证同一绑定同时只有一个导入动作；Redis 关闭时 cache.SetNX 恒为成功，退化为只靠未完成任务检查。
func (s *Service) lockBinding(ctx context.Context, bindingID uint) (func(), error) {
	key := fmt.Sprintf("zovocard:binding:%d", bindingID)
	acquired, err := cache.SetNX(ctx, key, "1", bindingLockTTL)
	if err != nil {
		return nil, fmt.Errorf("lock zovocard binding: %w", err)
	}
	if !acquired {
		return nil, zovocardcontract.ErrJobInProgress
	}
	return func() {
		if err := cache.Del(context.WithoutCancel(ctx), key); err != nil {
			logger.Warnw("zovocard_binding_unlock_failed", "binding_id", bindingID, "error", err)
		}
	}, nil
}

func (s *Service) finishWithError(job *zovocarddomain.Job, status string, cause error) *zovocarddomain.Job {
	now := s.now()
	updated := *job
	updated.Status = status
	updated.ErrorMessage = truncate(cause.Error(), maxErrorMessageLen)
	updated.Imported = 0
	updated.FeeMinor = 0
	updated.CardSecretBatchID = nil
	if status == zovocarddomain.JobStatusFailed {
		updated.FinishedAt = &now
	}
	if err := s.jobs.Update(&updated); err != nil {
		logger.Errorw("zovocard_job_update_failed", "job_id", job.ID, "status", status, "error", err)
	}
	return &updated
}

func newJob(binding *zovocarddomain.Binding, kind, trigger string, adminID uint) *zovocarddomain.Job {
	job := &zovocarddomain.Job{
		BindingID:      binding.ID,
		ProductID:      binding.ProductID,
		SKUID:          binding.SKUID,
		Plan:           binding.Plan,
		PaymentCountry: binding.PaymentCountry,
		Kind:           kind,
		Trigger:        trigger,
		Status:         zovocarddomain.JobStatusPending,
	}
	if adminID > 0 {
		job.AdminID = &adminID
	}
	return job
}

func newIdempotencyKey() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate idempotency key: %w", err)
	}
	return "dujiao-zc-" + hex.EncodeToString(buf), nil
}

// truncate 按字节截断但不切断 UTF-8 字符，PostgreSQL 拒绝非法 UTF-8。
func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	cut := value[:limit]
	for !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut
}
