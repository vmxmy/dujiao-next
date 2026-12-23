package application

import (
	"errors"
	"fmt"
	"maps"

	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
)

// ListBatches 返回某个供应商自己的供货批次。
func (s *Service) ListBatches(supplierID uint, page, pageSize int) ([]BatchView, int64, error) {
	views, total, err := s.ListAdminBatches(supplycontract.BatchFilter{SupplierID: supplierID, Page: page, PageSize: pageSize})
	if err != nil {
		return nil, 0, err
	}
	own := make([]BatchView, 0, len(views))
	for _, view := range views {
		own = append(own, view.BatchView)
	}
	return own, total, nil
}

// ListItems 返回某个供应商自己的成品号，字段已打码。
func (s *Service) ListItems(supplierID uint, filter supplycontract.ItemFilter) ([]ItemView, int64, error) {
	filter.SupplierID = supplierID
	items, total, err := s.store.ListItems(filter)
	if err != nil {
		return nil, 0, err
	}
	views, err := s.itemViews(items)
	return views, total, err
}

// GetItem 返回某个供应商自己的成品号；别人的号按不存在处理。
func (s *Service) GetItem(supplierID, id uint) (*ItemDetail, error) {
	item, err := s.ownItem(supplierID, id)
	if err != nil {
		return nil, err
	}
	views, err := s.itemViews([]supplydomain.Item{*item})
	if err != nil {
		return nil, err
	}
	accountType, err := s.accountTypeOf(*item)
	if err != nil {
		return nil, err
	}
	return &ItemDetail{ItemView: views[0], AccountType: *accountType}, nil
}

// UpdateItem 修改一个待审核的成品号，未提供的字段保持原值。
func (s *Service) UpdateItem(id uint, input UpdateItemInput) ([]RowError, error) {
	item, err := s.ownItem(input.SupplierID, id)
	if err != nil {
		return nil, err
	}
	if item.Status != supplydomain.ItemStatusPending {
		return nil, supplycontract.ErrItemState
	}
	if item.Revision != input.Revision {
		return nil, supplycontract.ErrItemChanged
	}
	supplier, err := s.supplierByID(item.SupplierID)
	if err != nil {
		return nil, err
	}
	accountType, err := s.accountTypeOf(*item)
	if err != nil {
		return nil, err
	}
	merged, err := s.mergeCredentials(*item, input.Values)
	if err != nil {
		return nil, err
	}
	var rowErrors []RowError
	values, fieldErrors := accountType.Normalize(merged, s.now())
	for _, fieldError := range fieldErrors {
		rowErrors = append(rowErrors, RowError{Row: 1, Field: fieldError.Field, Code: fieldError.Code})
	}
	price, ok := parsePrice(input.SupplyPrice, supplier.IsSelf())
	if !ok {
		rowErrors = append(rowErrors, RowError{Row: 1, Field: supplydomain.InputSupplyPrice, Code: supplydomain.FieldErrInvalidPrice})
	}
	if len(rowErrors) > 0 {
		return rowErrors, nil
	}
	updated, err := s.withCredentials(*item, *accountType, values)
	if err != nil {
		return nil, err
	}
	updated.SupplyPrice = price
	if input.PaymentProofID > 0 {
		updated.PaymentProofID = input.PaymentProofID
	}
	return s.saveEdit(*item, updated, *accountType)
}

func (s *Service) saveEdit(before, updated supplydomain.Item, accountType supplydomain.AccountType) ([]RowError, error) {
	var rowErrors []RowError
	err := s.store.WithinTransaction(func(tx supplycontract.Store) error {
		active, err := tx.LockActiveSupplier(updated.SupplierID)
		if err != nil {
			return err
		}
		if !active {
			return supplycontract.ErrSupplierDisabled
		}
		conflicts, err := findConflicts(tx, accountType, updated.SupplierID, []draftRow{{row: 1}}, []supplydomain.Item{updated})
		if err != nil {
			return err
		}
		for _, conflict := range conflicts {
			// 沿用原凭证时它必然已被自己引用，不算重复使用。
			if conflict.Field == supplydomain.InputPaymentProof && updated.PaymentProofID == before.PaymentProofID {
				continue
			}
			rowErrors = append(rowErrors, conflict)
		}
		if len(rowErrors) > 0 {
			return errRejectedRows
		}
		saved, err := tx.UpdateItem(updated)
		if err != nil {
			return err
		}
		if !saved {
			return supplycontract.ErrItemChanged
		}
		if err := tx.ReleaseItemClaims(updated.ID); err != nil {
			return err
		}
		return tx.CreateClaims(claimsOf(accountType, updated))
	})
	if errors.Is(err, errRejectedRows) {
		return rowErrors, nil
	}
	return nil, err
}

// mergeCredentials 解密原值并套用改动；空串表示清空该字段。
func (s *Service) mergeCredentials(item supplydomain.Item, changes map[string]string) (map[string]string, error) {
	current, err := s.vault.openCredentials(item.CredentialCipher)
	if err != nil {
		return nil, err
	}
	merged := maps.Clone(current)
	maps.Copy(merged, changes)
	return merged, nil
}

// WithdrawItem 撤回一个待审核的成品号并释放占用。
func (s *Service) WithdrawItem(supplierID, id uint) error {
	item, err := s.ownItem(supplierID, id)
	if err != nil {
		return err
	}
	if item.Status != supplydomain.ItemStatusPending {
		return supplycontract.ErrItemState
	}
	updated := *item
	updated.Status = supplydomain.ItemStatusWithdrawn
	return s.saveTransition(updated)
}

// RequestDelist 供应商对已通过的成品号申请下架，由后台处理。
func (s *Service) RequestDelist(supplierID, id uint, rawReason string) error {
	reason, err := requireReason(rawReason)
	if err != nil {
		return err
	}
	item, err := s.ownItem(supplierID, id)
	if err != nil {
		return err
	}
	if item.Status != supplydomain.ItemStatusApproved || item.DelistRequestedAt != nil {
		return supplycontract.ErrItemState
	}
	switch status, err := s.saleStatusOf(*item); {
	case err != nil:
		return err
	case status == supplydomain.SaleStatusSold:
		return supplycontract.ErrItemSold
	case status == supplydomain.SaleStatusPendingDelist:
		return supplycontract.ErrItemState
	}
	now := s.now()
	updated := *item
	updated.DelistRequestedAt = &now
	updated.DelistRequestReason = reason
	updated.DelistDismissReason = ""
	return s.saveTransition(updated)
}

// saveTransition 保存不涉及卡密库存的状态变更；进入关闭状态时记录关闭时间，并在同一事务内释放占用。
func (s *Service) saveTransition(updated supplydomain.Item) error {
	if updated.IsClosed() {
		now := s.now()
		updated.ClosedAt = &now
	}
	return s.store.WithinTransaction(func(tx supplycontract.Store) error {
		saved, err := tx.UpdateItem(updated)
		if err != nil {
			return fmt.Errorf("update supply item: %w", err)
		}
		if !saved {
			return supplycontract.ErrItemChanged
		}
		if !updated.IsClosed() {
			return nil
		}
		return tx.ReleaseItemClaims(updated.ID)
	})
}

func (s *Service) ownItem(supplierID, id uint) (*supplydomain.Item, error) {
	item, err := s.itemByID(id)
	if err != nil {
		return nil, err
	}
	if item.SupplierID != supplierID {
		return nil, supplycontract.ErrItemNotFound
	}
	return item, nil
}

func (s *Service) itemByID(id uint) (*supplydomain.Item, error) {
	item, err := s.store.ItemByID(id)
	if err != nil {
		return nil, err
	}
	if item == nil {
		return nil, supplycontract.ErrItemNotFound
	}
	return item, nil
}

func (s *Service) accountTypeOf(item supplydomain.Item) (*supplydomain.AccountType, error) {
	accountTypes, err := s.store.AccountTypesByIDs([]uint{item.AccountTypeID})
	if err != nil {
		return nil, err
	}
	if len(accountTypes) == 0 {
		return nil, supplycontract.ErrAccountTypeNotFound
	}
	return &accountTypes[0], nil
}

func (s *Service) itemViews(items []supplydomain.Item) ([]ItemView, error) {
	productIDs := make([]uint, 0, len(items))
	skuIDs := make([]uint, 0, len(items))
	for _, item := range items {
		productIDs = append(productIDs, item.ProductID)
		skuIDs = append(skuIDs, item.SKUID)
	}
	labels, err := s.loadLabels(productIDs, skuIDs)
	if err != nil {
		return nil, err
	}
	saleStatuses, err := s.saleStatuses(items)
	if err != nil {
		return nil, err
	}
	deliveries, err := s.deliveriesByItem(items)
	if err != nil {
		return nil, err
	}
	views := make([]ItemView, 0, len(items))
	for _, item := range items {
		views = append(views, ItemView{
			ID: item.ID, BatchID: item.BatchID, Status: item.Status, SaleStatus: saleStatuses[item.ID], Revision: item.Revision,
			AccountTypeID: item.AccountTypeID, MaskedFields: item.MaskedFields, SupplyPrice: item.SupplyPrice,
			PaymentProofID: item.PaymentProofID, StatusReason: item.StatusReason,
			DelistRequestedAt: item.DelistRequestedAt, DelistRequestReason: item.DelistRequestReason,
			DelistDismissReason: item.DelistDismissReason, PurgedAt: item.PurgedAt, CreatedAt: item.CreatedAt, UpdatedAt: item.UpdatedAt,
			DeliveryStatus: supplierDeliveryStatus(deliveries[item.ID]),
			ProductLabel:   labels.label(item.ProductID, item.SKUID),
		})
	}
	return views, nil
}

func (s *Service) deliveriesByItem(items []supplydomain.Item) (map[uint]supplydomain.Delivery, error) {
	ids := make([]uint, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	rows, err := s.store.DeliveriesByItemIDs(ids)
	if err != nil {
		return nil, err
	}
	byItem := make(map[uint]supplydomain.Delivery, len(rows))
	for _, row := range rows {
		byItem[row.ItemID] = row
	}
	return byItem, nil
}

func supplierDeliveryStatus(delivery supplydomain.Delivery) string {
	if delivery.RefundKind == supplydomain.RefundKindGoodwill {
		return supplydomain.DeliveryStatusActive
	}
	return delivery.Status
}

// ItemSummaries 返回一组成品号的打码摘要，供售后与结算页面引用。
func (s *Service) ItemSummaries(itemIDs []uint) (map[uint]supplycontract.ItemSummary, error) {
	items, err := s.store.ItemsByIDs(unique(itemIDs))
	if err != nil {
		return nil, err
	}
	productIDs := make([]uint, 0, len(items))
	skuIDs := make([]uint, 0, len(items))
	supplierIDs := make([]uint, 0, len(items))
	for _, item := range items {
		productIDs = append(productIDs, item.ProductID)
		skuIDs = append(skuIDs, item.SKUID)
		supplierIDs = append(supplierIDs, item.SupplierID)
	}
	labels, err := s.loadLabels(productIDs, skuIDs)
	if err != nil {
		return nil, err
	}
	suppliers, err := s.suppliersByID(supplierIDs)
	if err != nil {
		return nil, err
	}
	types, err := s.accountTypesOf(items)
	if err != nil {
		return nil, err
	}
	summaries := make(map[uint]supplycontract.ItemSummary, len(items))
	for _, item := range items {
		accountType := types[item.AccountTypeID]
		label := labels.label(item.ProductID, item.SKUID)
		summaries[item.ID] = supplycontract.ItemSummary{
			ItemID: item.ID, SupplierID: item.SupplierID, SupplierName: suppliers[item.SupplierID].Name, AccountType: accountType.Name,
			LoginAccount: item.MaskedFields[accountType.KeyByRole(supplydomain.FieldRoleLoginAccount)],
			ProductID:    item.ProductID, SKUID: item.SKUID, ProductTitle: label.ProductTitle, SKUSpecValues: label.SKUSpecValues,
		}
	}
	return summaries, nil
}
