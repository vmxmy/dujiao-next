package application

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/logger"
	cardsecretdomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
	zovocardcontract "github.com/dujiao-next/internal/modules/zovocard/contract"
	zovocarddomain "github.com/dujiao-next/internal/modules/zovocard/domain"
)

const (
	reconcilePageSize = 200
	reconcileMaxPages = 100 // 2 万张 unused 封顶；超出视为扫描不完整
	maxConfirmPerRun  = 30  // 单轮最多逐张核实的候选数，限制对卡台的请求量
	heldPageSize      = 500
	importedLookup    = 500
)

var errScanIncomplete = errors.New("zovocard unused scan is incomplete")

// unusedSnapshot 是卡台 unused 码的一次完整快照：卡台 CDK ID → 套餐。
type unusedSnapshot map[int64]string

// scanUnused 翻页读完卡台全部 unused 码（不带套餐过滤，含已售未兑换的码）。
// 只有每页 total 一致且去重后的张数等于 total 才算完整；其余情况都返回错误，调用方据此什么都不做。
func (s *Service) scanUnused(ctx context.Context, creds zovocardcontract.Credentials) (unusedSnapshot, error) {
	snapshot := unusedSnapshot{}
	total := -1
	for page := 1; ; page++ {
		if page > reconcileMaxPages {
			return nil, fmt.Errorf("%w: more than %d pages", errScanIncomplete, reconcileMaxPages)
		}
		result, err := s.listUnusedPage(ctx, creds, page)
		if err != nil {
			return nil, wrapQueryError(err)
		}
		if total >= 0 && result.Total != total {
			return nil, fmt.Errorf("%w: total changed from %d to %d", errScanIncomplete, total, result.Total)
		}
		total = result.Total
		for _, cdk := range result.Items {
			if cdk.ID <= 0 {
				return nil, fmt.Errorf("%w: item without id", errScanIncomplete)
			}
			snapshot[cdk.ID] = cdk.Plan
		}
		if len(result.Items) < reconcilePageSize || page*reconcilePageSize >= total {
			break
		}
	}
	if len(snapshot) != total {
		return nil, fmt.Errorf("%w: collected %d distinct codes, total is %d", errScanIncomplete, len(snapshot), total)
	}
	return snapshot, nil
}

func (s *Service) listUnusedPage(ctx context.Context, creds zovocardcontract.Credentials, page int) (*zovocardcontract.CDKPage, error) {
	queryCtx, cancel := context.WithTimeout(ctx, providerQueryTimeout)
	defer cancel()
	return s.provider.ListCDKs(queryCtx, creds, zovocardcontract.ListCDKsQuery{
		Page:     page,
		PageSize: reconcilePageSize,
		Status:   cdkStatusUnused,
	})
}

// loadHeld 取独角仍在售、且 keep 接受的卡台来源卡密并关联导入记录，按卡密 ID 升序；找不到导入记录的旧数据只计数。
func (s *Service) loadHeld(keep func(cardsecretdomain.Secret) bool) (held []zovocarddomain.HeldCode, unlinked int, err error) {
	var afterID uint
	for {
		secrets, err := s.heldStock.ListAvailableBySource(constants.CardSecretSourceZovoCard, afterID, heldPageSize)
		if err != nil {
			return nil, 0, err
		}
		if len(secrets) == 0 {
			break
		}
		kept := make([]cardsecretdomain.Secret, 0, len(secrets))
		ids := make([]uint, 0, len(secrets))
		for _, secret := range secrets {
			if keep(secret) {
				kept = append(kept, secret)
				ids = append(ids, secret.ID)
			}
		}
		imported, err := s.importedCDKs.ListByCardSecretIDs(ids)
		if err != nil {
			return nil, 0, err
		}
		providerIDs := make(map[uint]int64, len(imported))
		for _, record := range imported {
			providerIDs[record.CardSecretID] = record.ProviderCDKID
		}
		for _, secret := range kept {
			providerID, ok := providerIDs[secret.ID]
			if !ok {
				unlinked++
				continue
			}
			held = append(held, zovocarddomain.HeldCode{CardSecretID: secret.ID, ProviderCDKID: providerID})
		}
		afterID = secrets[len(secrets)-1].ID
		if len(secrets) < heldPageSize {
			break
		}
	}
	return held, unlinked, nil
}

type confirmation struct {
	dead       []zovocarddomain.DeadCode
	missing    int
	unverified int
	cursor     int64
}

// confirm 对「独角在售但不在 unused 快照里」的候选逐张问卡台。候选只是值得去问的名单，不是结论：
// 只有卡台明确回答了非 unused 状态才进入 dead，查不到只计 missing。
// 候选按卡台 CDK ID 排序，从上一轮游标之后接着核实，到末尾回绕，保证每张码最终都被问到。
func (s *Service) confirm(ctx context.Context, creds zovocardcontract.Credentials, candidates []zovocarddomain.HeldCode, cursor int64) confirmation {
	result := confirmation{cursor: cursor}
	if len(candidates) == 0 {
		return result
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].ProviderCDKID < candidates[j].ProviderCDKID })
	split := sort.Search(len(candidates), func(i int) bool { return candidates[i].ProviderCDKID > cursor })
	rotated := append(append(make([]zovocarddomain.HeldCode, 0, len(candidates)), candidates[split:]...), candidates[:split]...)
	batch := rotated[:min(len(rotated), maxConfirmPerRun)]
	result.unverified = len(rotated) - len(batch)

	for i, held := range batch {
		cdk, err := s.findCDK(ctx, creds, held.ProviderCDKID)
		if err != nil {
			logger.Warnw("zovocard_reconcile_find_cdk_failed", "provider_cdk_id", held.ProviderCDKID, "error", err)
			result.unverified += len(batch) - i
			return result
		}
		result.cursor = held.ProviderCDKID
		if cdk == nil {
			result.missing++
			continue
		}
		if dead, ok := zovocarddomain.ConfirmDead(held, cdk.ID, cdk.Status); ok {
			result.dead = append(result.dead, dead)
		}
	}
	return result
}

func (s *Service) findCDK(ctx context.Context, creds zovocardcontract.Credentials, providerCDKID int64) (*zovocardcontract.CDK, error) {
	queryCtx, cancel := context.WithTimeout(ctx, providerQueryTimeout)
	defer cancel()
	return s.provider.FindCDK(queryCtx, creds, providerCDKID)
}

// withdraw 在一个事务内下架确认失效的码并落标记，只接受 DeadCode。
// 下架是对 available 行的条件更新：已被订单占用的卡密保持原样，标记为未下架，留给人工售后。
func (s *Service) withdraw(dead []zovocarddomain.DeadCode, at time.Time) (withdrawn, sold int, err error) {
	if len(dead) == 0 {
		return 0, 0, nil
	}
	ids := make([]uint, 0, len(dead))
	for _, code := range dead {
		ids = append(ids, code.Held().CardSecretID)
	}
	err = s.transactions.WithinTransaction(func(tx zovocardcontract.TransactionRepositories) error {
		done, err := tx.CardSecrets.WithdrawAvailable(ids, at)
		if err != nil {
			return err
		}
		doneSet := make(map[uint]bool, len(done))
		for _, id := range done {
			doneSet[id] = true
		}
		marks := make([]zovocardcontract.DeadMark, 0, len(dead))
		for _, code := range dead {
			marks = append(marks, zovocardcontract.DeadMark{
				ProviderCDKID: code.Held().ProviderCDKID,
				Status:        code.Status(),
				Withdrawn:     doneSet[code.Held().CardSecretID],
			})
		}
		withdrawn, sold = len(done), len(dead)-len(done)
		return tx.ImportedCDKs.MarkDead(marks, at)
	})
	if err != nil {
		return 0, 0, err
	}
	return withdrawn, sold, nil
}

func (s *Service) importedAmong(ids []int64) (map[int64]zovocarddomain.ImportedCDK, error) {
	imported := make(map[int64]zovocarddomain.ImportedCDK)
	for start := 0; start < len(ids); start += importedLookup {
		found, err := s.importedCDKs.ListByProviderIDs(ids[start:min(start+importedLookup, len(ids))])
		if err != nil {
			return nil, err
		}
		for _, record := range found {
			imported[record.ProviderCDKID] = record
		}
	}
	return imported, nil
}

func linkedSecretIDs(records []zovocarddomain.ImportedCDK) []uint {
	ids := make([]uint, 0, len(records))
	for _, record := range records {
		if record.CardSecretID != 0 {
			ids = append(ids, record.CardSecretID)
		}
	}
	return ids
}

// loadSecrets 按卡密 ID 读出行，软删除的行也在内。
func loadSecrets(reader zovocardcontract.SecretStateReader, ids []uint) (map[uint]cardsecretdomain.Secret, error) {
	rows := make(map[uint]cardsecretdomain.Secret, len(ids))
	for start := 0; start < len(ids); start += importedLookup {
		found, err := reader.ListByIDsWithDeleted(ids[start:min(start+importedLookup, len(ids))])
		if err != nil {
			return nil, err
		}
		for _, row := range found {
			rows[row.ID] = row
		}
	}
	return rows, nil
}

func secretRow(rows map[uint]cardsecretdomain.Secret, id uint) *cardsecretdomain.Secret {
	row, ok := rows[id]
	if !ok {
		return nil
	}
	return &row
}
