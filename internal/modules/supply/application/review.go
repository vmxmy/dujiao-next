package application

import (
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
	return &AdminItemDetail{
		AdminItemView: views[0], AccountType: *accountType, HandoverChecks: item.HandoverChecks,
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

// ApproveItem 通过一个成品号。结果只是「已通过，待上架」，不写卡密库存。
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
	return s.saveTransition(updated)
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

// DelistItem 下架一个已通过的成品号；供应商的下架申请也由它受理。
func (s *Service) DelistItem(id, adminID uint, rawReason string) error {
	reason, err := requireReason(rawReason)
	if err != nil {
		return err
	}
	item, err := s.itemByID(id)
	if err != nil {
		return err
	}
	if item.Status != supplydomain.ItemStatusApproved {
		return supplycontract.ErrItemState
	}
	now := s.now()
	updated := *item
	updated.Status = supplydomain.ItemStatusDelisted
	updated.StatusReason = reason
	updated.DelistedBy = &adminID
	updated.DelistedAt = &now
	updated.DelistRequestedAt = nil
	return s.saveTransition(updated)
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

// DelistBatch 下架一个批次内全部未售的成品号，返回下架数量。
func (s *Service) DelistBatch(batchID, adminID uint, rawReason string) (int64, error) {
	reason, err := requireReason(rawReason)
	if err != nil {
		return 0, err
	}
	batch, err := s.store.BatchByID(batchID)
	if err != nil {
		return 0, err
	}
	if batch == nil {
		return 0, supplycontract.ErrBatchNotFound
	}
	var delisted int64
	err = s.store.WithinTransaction(func(tx supplycontract.Store) error {
		delisted, err = delistScope(tx, supplycontract.DelistScope{BatchID: batchID},
			supplycontract.Delisting{AdminID: adminID, Reason: reason, At: s.now()})
		return err
	})
	return delisted, err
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
	adminViews := make([]AdminItemView, 0, len(items))
	for i, item := range items {
		supplier := suppliers[item.SupplierID]
		adminViews = append(adminViews, AdminItemView{
			ItemView: views[i], SupplierID: item.SupplierID, SupplierName: supplier.Name, IsSelf: supplier.IsSelf(),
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
