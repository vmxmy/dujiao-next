package application

import (
	"slices"

	"github.com/dujiao-next/internal/modules/supply/application/settlement"
	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
)

const maxHistoryEntries = 50

// ListAdminBatches 返回供货批次，可按供应商筛选。
func (s *Service) ListAdminBatches(filter supplycontract.BatchFilter) ([]AdminBatchView, int64, error) {
	batches, total, err := s.store.ListBatches(filter)
	if err != nil {
		return nil, 0, err
	}
	batchIDs := make([]uint, 0, len(batches))
	productIDs := make([]uint, 0, len(batches))
	skuIDs := make([]uint, 0, len(batches))
	supplierIDs := make([]uint, 0, len(batches))
	for _, batch := range batches {
		batchIDs = append(batchIDs, batch.ID)
		productIDs = append(productIDs, batch.ProductID)
		skuIDs = append(skuIDs, batch.SKUID)
		supplierIDs = append(supplierIDs, batch.SupplierID)
	}
	counts, err := s.store.BatchStatusCounts(batchIDs)
	if err != nil {
		return nil, 0, err
	}
	labels, err := s.loadLabels(productIDs, skuIDs)
	if err != nil {
		return nil, 0, err
	}
	suppliers, err := s.suppliersByID(supplierIDs)
	if err != nil {
		return nil, 0, err
	}
	views := make([]AdminBatchView, 0, len(batches))
	for _, batch := range batches {
		views = append(views, AdminBatchView{
			BatchView: BatchView{
				ID: batch.ID, Source: batch.Source, ItemCount: batch.ItemCount,
				SourceDeclaredAt: batch.SourceDeclaredAt, CreatedAt: batch.CreatedAt,
				ProductLabel: labels.label(batch.ProductID, batch.SKUID), StatusCounts: counts[batch.ID],
			},
			SupplierID: batch.SupplierID, SupplierName: suppliers[batch.SupplierID].Name,
		})
	}
	return views, total, nil
}

// ListAdminItems 返回成品号，可按供应商、批次、状态与下架申请筛选。
func (s *Service) ListAdminItems(filter supplycontract.ItemFilter) ([]AdminItemView, int64, error) {
	items, total, err := s.store.ListItems(filter)
	if err != nil {
		return nil, 0, err
	}
	views, err := s.adminItemViews(items)
	return views, total, err
}

// GetAdminItem 返回审核详情，附带同一主邮箱过去的驳回、撤回与下架记录。
func (s *Service) GetAdminItem(id uint) (*AdminItemDetail, error) {
	item, err := s.itemByID(id)
	if err != nil {
		return nil, err
	}
	views, err := s.adminItemViews([]supplydomain.Item{*item})
	if err != nil {
		return nil, err
	}
	accountType, err := s.accountTypeOf(*item)
	if err != nil {
		return nil, err
	}
	history, err := s.history(*item)
	if err != nil {
		return nil, err
	}
	violations, err := s.store.ViolationHistory(id)
	if err != nil {
		return nil, err
	}
	return &AdminItemDetail{
		ViolationHistory: violations,
		AdminItemView:    views[0], AccountType: *accountType, HandoverChecks: item.HandoverChecks,
		RequiredChecks: supplydomain.HandoverChecks(), History: history,
	}, nil
}

func (s *Service) history(item supplydomain.Item) ([]HistoryEntry, error) {
	closed, err := s.store.ClosedItemsByEmailHash(item.PrimaryEmailHash, item.ID, maxHistoryEntries)
	if err != nil {
		return nil, err
	}
	supplierIDs := make([]uint, 0, len(closed))
	for _, past := range closed {
		supplierIDs = append(supplierIDs, past.SupplierID)
	}
	suppliers, err := s.suppliersByID(supplierIDs)
	if err != nil {
		return nil, err
	}
	entries := make([]HistoryEntry, 0, len(closed))
	for _, past := range closed {
		entries = append(entries, HistoryEntry{
			ItemID: past.ID, SupplierID: past.SupplierID, SupplierName: suppliers[past.SupplierID].Name,
			Status: past.Status, StatusReason: past.StatusReason, CreatedAt: past.CreatedAt, UpdatedAt: past.UpdatedAt,
		})
	}
	return entries, nil
}

// ApproveItem 通过一个成品号，并在同一事务内上架。
func (s *Service) ApproveItem(id, adminID uint, input ApproveInput) error {
	item, err := s.reviewable(id, input.Revision)
	if err != nil {
		return err
	}
	if !supplydomain.HandoverComplete(input.HandoverChecks) {
		return supplycontract.ErrHandoverIncomplete
	}
	price, ok := parsePrice(input.SupplyPrice, true)
	if !ok || !price.Equal(item.SupplyPrice.Decimal) {
		return supplycontract.ErrPriceMismatch
	}
	updated := s.reviewed(*item, adminID, supplydomain.ItemStatusApproved, "")
	updated.HandoverChecks = supplydomain.HandoverChecks()
	return s.saveListed(updated)
}

// RejectItem 驳回一个成品号并释放占用。
func (s *Service) RejectItem(id, adminID uint, revision int, rawReason string) error {
	reason, err := requireReason(rawReason)
	if err != nil {
		return err
	}
	item, err := s.reviewable(id, revision)
	if err != nil {
		return err
	}
	return s.saveTransition(s.reviewed(*item, adminID, supplydomain.ItemStatusRejected, reason))
}

func (s *Service) reviewable(id uint, revision int) (*supplydomain.Item, error) {
	item, err := s.itemByID(id)
	if err != nil {
		return nil, err
	}
	if item.Status != supplydomain.ItemStatusPending {
		return nil, supplycontract.ErrItemState
	}
	if item.Revision != revision {
		return nil, supplycontract.ErrItemChanged
	}
	return item, nil
}

func (s *Service) reviewed(item supplydomain.Item, adminID uint, status, reason string) supplydomain.Item {
	now := s.now()
	item.Status = status
	item.StatusReason = reason
	item.ReviewedBy = &adminID
	item.ReviewedAt = &now
	return item
}

// DelistItem 下架一个已通过的成品号；供应商的下架申请也由它受理。仍被订单占用时记为待下架。
func (s *Service) DelistItem(id, adminID uint, rawReason string) (supplycontract.DelistResult, error) {
	reason, err := requireReason(rawReason)
	if err != nil {
		return supplycontract.DelistResult{}, err
	}
	item, err := s.itemByID(id)
	if err != nil {
		return supplycontract.DelistResult{}, err
	}
	if item.Status != supplydomain.ItemStatusApproved {
		return supplycontract.DelistResult{}, supplycontract.ErrItemState
	}
	result, err := s.delistLocked(item.SupplierID, supplycontract.DelistScope{ItemID: id}, adminID, reason)
	if err == nil && result == (supplycontract.DelistResult{}) {
		err = supplycontract.ErrItemSold
	}
	return result, err
}

// DismissDelistRequest 驳回供应商的下架申请，成品号保持已通过。
func (s *Service) DismissDelistRequest(id uint, rawReason string) error {
	reason, err := requireReason(rawReason)
	if err != nil {
		return err
	}
	item, err := s.itemByID(id)
	if err != nil {
		return err
	}
	if item.Status != supplydomain.ItemStatusApproved || item.DelistRequestedAt == nil {
		return supplycontract.ErrItemState
	}
	updated := *item
	updated.DelistRequestedAt = nil
	updated.DelistDismissReason = reason
	return s.saveTransition(updated)
}

// DelistBatch 下架一个批次内全部未售的成品号。
func (s *Service) DelistBatch(batchID, adminID uint, rawReason string) (supplycontract.DelistResult, error) {
	reason, err := requireReason(rawReason)
	if err != nil {
		return supplycontract.DelistResult{}, err
	}
	batch, err := s.store.BatchByID(batchID)
	if err != nil {
		return supplycontract.DelistResult{}, err
	}
	if batch == nil {
		return supplycontract.DelistResult{}, supplycontract.ErrBatchNotFound
	}
	return s.delistLocked(batch.SupplierID, supplycontract.DelistScope{BatchID: batchID}, adminID, reason)
}

// MarkItemViolation 把一个成品号标记为盗号、盗刷或虚假凭证。
func (s *Service) MarkItemViolation(id uint, input ViolationInput) (ViolationResult, error) {
	item, err := s.itemByID(id)
	if err != nil {
		return ViolationResult{}, err
	}
	return s.markViolation(item.SupplierID, supplycontract.DelistScope{ItemID: id}, input)
}

// MarkBatchViolation 标记一个批次内全部还没有标记过的成品号。
func (s *Service) MarkBatchViolation(id uint, input ViolationInput) (ViolationResult, error) {
	batch, err := s.store.BatchByID(id)
	if err != nil {
		return ViolationResult{}, err
	}
	if batch == nil {
		return ViolationResult{}, supplycontract.ErrBatchNotFound
	}
	return s.markViolation(batch.SupplierID, supplycontract.DelistScope{BatchID: id}, input)
}

// markViolation 在一个事务内登记违规、下架未售的号，并收回已生成的应结：未付的作废，已付的记为欠款。
func (s *Service) markViolation(supplierID uint, scope supplycontract.DelistScope, input ViolationInput) (ViolationResult, error) {
	if !slices.Contains(supplydomain.ViolationKinds(), input.Kind) {
		return ViolationResult{}, supplycontract.ErrViolationKindInvalid
	}
	reason, err := requireReason(input.Reason)
	if err != nil {
		return ViolationResult{}, err
	}
	basis, err := requireReason(input.Basis)
	if err != nil {
		return ViolationResult{}, err
	}
	now := s.now()
	var result ViolationResult
	err = s.store.WithinTransaction(func(tx supplycontract.Store) error {
		if err := tx.LockSupplier(supplierID); err != nil {
			return err
		}
		items, err := tx.ItemsInScope(scope)
		if err != nil {
			return err
		}
		marked := make([]uint, 0, len(items))
		for _, item := range items {
			created, err := tx.CreateViolation(&supplydomain.Violation{
				ItemID: item.ID, ActiveItemID: &item.ID, SupplierID: supplierID, Kind: input.Kind, Reason: reason, Basis: basis, AdminID: input.AdminID, CreatedAt: now,
			})
			if err != nil {
				return err
			}
			if created {
				marked = append(marked, item.ID)
			}
		}
		if len(marked) == 0 {
			return supplycontract.ErrViolationExists
		}
		result = ViolationResult{Marked: len(marked)}
		if result.DelistResult, err = delist(tx, scope, supplycontract.Delisting{AdminID: input.AdminID, Reason: reason, At: now}); err != nil {
			return err
		}
		deliveries, err := tx.DeliveriesByItemIDs(marked)
		if err != nil {
			return err
		}
		for _, delivery := range deliveries {
			kind, err := settlement.Sync(tx, delivery.ID, settlement.Change{Reason: reason, AdminID: input.AdminID, At: now})
			if err != nil {
				return err
			}
			switch kind {
			case supplydomain.EntryVoid:
				result.Voided++
			case supplydomain.EntryDebt:
				result.Owed++
			}
		}
		return nil
	})
	if err != nil {
		return ViolationResult{}, err
	}
	return result, nil
}

// RevokeViolation 撤销一个号的违规，只由超级管理员调用。应结按撤销后的事实恢复，
// 登录账号与主邮箱的录入禁止随之解除；已下架的号不会自动重新上架。
func (s *Service) RevokeViolation(id, adminID uint, rawReason string) error {
	reason, err := requireReason(rawReason)
	if err != nil {
		return err
	}
	item, err := s.itemByID(id)
	if err != nil {
		return err
	}
	now := s.now()
	return s.store.WithinTransaction(func(tx supplycontract.Store) error {
		if err := tx.LockSupplier(item.SupplierID); err != nil {
			return err
		}
		revoked, err := tx.RevokeViolation(id, adminID, reason, now)
		if err != nil {
			return err
		}
		if !revoked {
			return supplycontract.ErrViolationNotFound
		}
		deliveries, err := tx.DeliveriesByItemIDs([]uint{id})
		if err != nil {
			return err
		}
		for _, delivery := range deliveries {
			if _, err := settlement.Sync(tx, delivery.ID, settlement.Change{Reason: reason, AdminID: adminID, At: now}); err != nil {
				return err
			}
		}
		return nil
	})
}

// RevealCredentials 先写查看记录再解密，记录写不进去就不给原文。
func (s *Service) RevealCredentials(input RevealInput) (map[string]string, error) {
	reason, err := requireReason(input.Reason)
	if err != nil {
		return nil, err
	}
	item, err := s.itemByID(input.ItemID)
	if err != nil {
		return nil, err
	}
	if item.PurgedAt != nil {
		return nil, supplycontract.ErrCredentialsPurged
	}
	if err := s.store.CreateAccessLog(&supplydomain.CredentialAccessLog{
		ItemID: item.ID, SupplierID: item.SupplierID, AdminID: input.AdminID, AdminUsername: input.AdminUsername,
		Reason: reason, ClientIP: input.ClientIP, RequestID: input.RequestID, CreatedAt: s.now(),
	}); err != nil {
		return nil, err
	}
	return s.vault.openCredentials(item.CredentialCipher)
}

func (s *Service) ListAccessLogs(filter supplycontract.AccessLogFilter) ([]supplydomain.CredentialAccessLog, int64, error) {
	return s.store.ListAccessLogs(filter)
}

func (s *Service) adminItemViews(items []supplydomain.Item) ([]AdminItemView, error) {
	views, err := s.itemViews(items)
	if err != nil {
		return nil, err
	}
	supplierIDs := make([]uint, 0, len(items))
	for _, item := range items {
		supplierIDs = append(supplierIDs, item.SupplierID)
	}
	suppliers, err := s.suppliersByID(supplierIDs)
	if err != nil {
		return nil, err
	}
	itemIDs := make([]uint, 0, len(items))
	for _, item := range items {
		itemIDs = append(itemIDs, item.ID)
	}
	violations, err := s.store.ViolationsByItemIDs(itemIDs)
	if err != nil {
		return nil, err
	}
	violationByItem := make(map[uint]*supplydomain.Violation, len(violations))
	for i := range violations {
		violationByItem[violations[i].ItemID] = &violations[i]
	}
	deliveries, err := s.deliveriesByItem(items)
	if err != nil {
		return nil, err
	}
	adminViews := make([]AdminItemView, 0, len(items))
	for i, item := range items {
		supplier := suppliers[item.SupplierID]
		adminViews = append(adminViews, AdminItemView{
			ItemView: views[i], SupplierID: item.SupplierID, SupplierName: supplier.Name, IsSelf: supplier.IsSelf(),
			RefundKind: deliveries[item.ID].RefundKind, Violation: violationByItem[item.ID],
			ReviewedBy: item.ReviewedBy, ReviewedAt: item.ReviewedAt, DelistedBy: item.DelistedBy, DelistedAt: item.DelistedAt,
		})
	}
	return adminViews, nil
}

func (s *Service) suppliersByID(ids []uint) (map[uint]supplydomain.Supplier, error) {
	suppliers, err := s.store.SuppliersByIDs(unique(ids))
	if err != nil {
		return nil, err
	}
	byID := make(map[uint]supplydomain.Supplier, len(suppliers))
	for _, supplier := range suppliers {
		byID[supplier.ID] = supplier
	}
	return byID, nil
}
