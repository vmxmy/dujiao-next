package application

import (
	"fmt"
	"slices"
	"time"

	"github.com/dujiao-next/internal/logger"
	cardsecretcontract "github.com/dujiao-next/internal/modules/cardsecret/contract"
	cardsecretdomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
)

// EnsureDeliverable 在事务内确认每个号的凭据都能解密，并按 cardSecretIDs 的顺序返回它们；任何一个失败都不能交付。
func (s *Service) EnsureDeliverable(items supplycontract.OrderItemStore, cardSecretIDs []uint) ([]supplydomain.Item, error) {
	rows, _, err := s.openDelivered(items, cardSecretIDs)
	return rows, err
}

// substituteAttempts 是并发下单抢走候选库存时重新挑选的次数。
const substituteAttempts = 3

// LockAvailable 从同一规格的可售库存锁定 count 个成品号，与下单使用相同的行锁；不够时返回空，不会返回一部分。
func (s *Service) LockAvailable(stock cardsecretcontract.Repository, productID, skuID uint, count int) ([]cardsecretdomain.Secret, error) {
	for range substituteAttempts {
		rows, err := stock.ListAvailableByProductForUpdate(productID, skuID, count)
		if err != nil {
			return nil, err
		}
		isPlain := func(row cardsecretdomain.Secret) bool { return row.Kind != cardsecretdomain.KindAccount }
		if len(rows) == count && !slices.ContainsFunc(rows, isPlain) {
			return rows, nil
		}
		// 等锁期间候选行被别的订单取走时查询会少返回几行：库存仍够就重新挑选，不能误报无货。
		left, err := stock.CountAvailable(productID, skuID)
		if err != nil {
			return nil, err
		}
		if left < int64(count) {
			break
		}
	}
	return nil, nil
}

// SwapViolations 在交付事务内把订单占用的违规号换成同规格的可售库存，并撤下违规号。
// 返回最终交付的行（顺序与 reserved 相同）以及改发行对应的违规号；库存不够换齐时返回 ErrSubstituteOutOfStock，由事务整体回滚。
// 先占住这些号的供应商：标记与撤销违规也要先取得它，因此两者谁先提交，结果就按谁算。
func (s *Service) SwapViolations(
	store supplycontract.Store, stock cardsecretcontract.Repository, orderID uint, reserved []cardsecretdomain.Secret, at time.Time,
) ([]cardsecretdomain.Secret, map[uint]uint, error) {
	cardIDs := make([]uint, 0, len(reserved))
	for _, card := range reserved {
		cardIDs = append(cardIDs, card.ID)
	}
	items, err := store.ItemsByCardSecretIDs(cardIDs)
	if err != nil {
		return nil, nil, err
	}
	itemByCard := make(map[uint]uint, len(items))
	itemIDs := make([]uint, 0, len(items))
	supplierIDs := make([]uint, 0, len(items))
	for _, item := range items {
		itemByCard[*item.CardSecretID] = item.ID
		itemIDs = append(itemIDs, item.ID)
		supplierIDs = append(supplierIDs, item.SupplierID)
	}
	supplierIDs = unique(supplierIDs)
	slices.Sort(supplierIDs)
	for _, id := range supplierIDs {
		if err := store.LockSupplier(id); err != nil {
			return nil, nil, err
		}
	}
	violations, err := store.ViolationsByItemIDs(itemIDs)
	if err != nil || len(violations) == 0 {
		return reserved, nil, err
	}
	violating := make(map[uint]bool, len(violations))
	for _, violation := range violations {
		violating[violation.ItemID] = true
	}

	type sku struct{ productID, skuID uint }
	needed := make(map[sku]int)
	var refused []uint
	for _, card := range reserved {
		if violating[itemByCard[card.ID]] {
			needed[sku{card.ProductID, card.SKUID}]++
			refused = append(refused, card.ID)
		}
	}
	substitutes := make(map[sku][]cardsecretdomain.Secret, len(needed))
	for key, count := range needed {
		rows, err := s.LockAvailable(stock, key.productID, key.skuID, count)
		if err != nil {
			return nil, nil, err
		}
		if len(rows) < count {
			return nil, nil, supplycontract.ErrSubstituteOutOfStock
		}
		substitutes[key] = rows
	}

	final := make([]cardsecretdomain.Secret, 0, len(reserved))
	swapped := make(map[uint]uint, len(refused))
	for _, card := range reserved {
		if !violating[itemByCard[card.ID]] {
			final = append(final, card)
			continue
		}
		key := sku{card.ProductID, card.SKUID}
		substitute := substitutes[key][0]
		substitutes[key] = substitutes[key][1:]
		swapped[substitute.ID] = itemByCard[card.ID]
		final = append(final, substitute)
	}
	withdrawn, err := stock.WithdrawReserved(orderID, refused, at)
	if err != nil {
		return nil, nil, err
	}
	if !withdrawn {
		return nil, nil, supplycontract.ErrItemChanged
	}
	return final, swapped, store.CloseWithdrawn(refused, at)
}

// HeldOrders 返回 orderIDs 中交付被扣住、等待后台处理的订单。
func (s *Service) HeldOrders(orderIDs []uint) ([]supplycontract.HeldOrder, error) {
	rows, err := s.store.OpenHoldsByOrderIDs(orderIDs)
	if err != nil {
		return nil, err
	}
	held := make([]supplycontract.HeldOrder, 0, len(rows))
	for _, row := range rows {
		held = append(held, supplycontract.HeldOrder{OrderID: row.OrderID, Reason: row.Reason})
	}
	return held, nil
}

// AlertDeliveryHeld 通知管理员有已付款订单因违规号无货可换而被扣住。
func (s *Service) AlertDeliveryHeld(orderNo string) {
	logger.Errorw("supply_delivery_held", "order_no", orderNo)
	if s.alerts == nil {
		return
	}
	if err := s.alerts.NotifyDeliveryHeld(orderNo); err != nil {
		logger.Warnw("supply_delivery_held_alert_failed", "order_no", orderNo, "error", err)
	}
}

// RecordDelivery 在交付事务内确认凭据可用，并为每个号写入交付记录与实付金额。
func (s *Service) RecordDelivery(store supplycontract.OrderItemStore, input supplycontract.DeliveryInput) error {
	items, err := s.EnsureDeliverable(store, input.CardSecretIDs)
	if err != nil {
		return err
	}
	at := input.At.UTC()
	shares := supplydomain.SplitPaid(input.PaidAmount, len(items))
	deliveries := make([]supplydomain.Delivery, 0, len(items))
	for i, item := range items {
		delivery := supplydomain.Delivery{
			OrderID: input.OrderID, ItemID: item.ID, CardSecretID: *item.CardSecretID, SupplierID: item.SupplierID,
			PaidAmount: shares[i], Status: supplydomain.DeliveryStatusActive, DeliveredAt: at, CreatedAt: at, UpdatedAt: at,
		}
		if swapped, ok := input.SwappedItems[*item.CardSecretID]; ok {
			delivery.SwappedItemID = &swapped
		}
		if input.Redelivery != nil {
			delivery.RedeliveredBy = &input.Redelivery.AdminID
			delivery.RedeliverReason = input.Redelivery.Reason
		}
		deliveries = append(deliveries, delivery)
	}
	return store.CreateDeliveries(deliveries)
}

// DeliveredAccounts 返回订单交付的全部成品号；已更换或已退款的号只有状态，不解密也不返回凭据。调用方必须先确认订单归属。
func (s *Service) DeliveredAccounts(orderID uint) ([]supplycontract.DeliveredAccount, error) {
	deliveries, items, types, err := s.deliveriesOf(orderID)
	if err != nil {
		return nil, err
	}
	active := make([]uint, 0, len(deliveries))
	for _, delivery := range deliveries {
		if delivery.Status == supplydomain.DeliveryStatusActive {
			active = append(active, delivery.CardSecretID)
		}
	}
	_, opened, err := s.openDelivered(s.store, active)
	if err != nil {
		s.AlertUndeliverable(active)
		return nil, err
	}
	accounts := make([]supplycontract.DeliveredAccount, 0, len(deliveries))
	for _, delivery := range deliveries {
		accountType := types[items[delivery.ItemID].AccountTypeID]
		account := supplycontract.DeliveredAccount{
			Status: delivery.Status, AccountType: accountType.Name, Fields: []supplycontract.DeliveredField{},
		}
		if delivery.Status == supplydomain.DeliveryStatusActive {
			values := opened[0]
			opened = opened[1:]
			for _, field := range accountType.Fields {
				if value := values[field.Key]; value != "" {
					account.Fields = append(account.Fields, supplycontract.DeliveredField{
						Key: field.Key, Type: field.Type, Labels: field.Labels, Value: value,
						Sensitive: field.Mask == supplydomain.MaskFull,
					})
				}
			}
		}
		accounts = append(accounts, account)
	}
	return accounts, nil
}

// MaskedAccounts 返回订单交付的全部成品号的打码内容与售后状态，供后台订单页使用。
func (s *Service) MaskedAccounts(orderID uint) ([]supplycontract.MaskedAccount, error) {
	deliveries, items, types, err := s.deliveriesOf(orderID)
	if err != nil {
		return nil, err
	}
	deliveryIDs := make([]uint, 0, len(deliveries))
	for _, delivery := range deliveries {
		deliveryIDs = append(deliveryIDs, delivery.ID)
	}
	open, err := s.store.OpenAfterSalesByDeliveryIDs(deliveryIDs)
	if err != nil {
		return nil, err
	}
	openByDelivery := make(map[uint]uint, len(open))
	for _, afterSale := range open {
		openByDelivery[afterSale.DeliveryID] = afterSale.ID
	}
	accounts := make([]supplycontract.MaskedAccount, 0, len(deliveries))
	for _, delivery := range deliveries {
		item := items[delivery.ItemID]
		accountType := types[item.AccountTypeID]
		fields := make([]supplycontract.MaskedField, 0, len(accountType.Fields))
		for _, field := range accountType.Fields {
			if value := item.MaskedFields[field.Key]; value != "" {
				fields = append(fields, supplycontract.MaskedField{Key: field.Key, Labels: field.Labels, Value: value})
			}
		}
		accounts = append(accounts, supplycontract.MaskedAccount{
			DeliveryID: delivery.ID, ItemID: item.ID, ReplacesDeliveryID: delivery.ReplacesID, SwappedItemID: delivery.SwappedItemID, OpenAfterSaleID: openByDelivery[delivery.ID],
			Status: delivery.Status, RefundKind: delivery.RefundKind, DeliveredAt: delivery.DeliveredAt,
			WarrantyEndsAt: delivery.DeliveredAt.Add(supplydomain.WarrantyPeriod), PaidAmount: delivery.PaidAmount,
			AccountType: accountType.Name, Fields: fields,
		})
	}
	return accounts, nil
}

func (s *Service) deliveriesOf(orderID uint) ([]supplydomain.Delivery, map[uint]supplydomain.Item, map[uint]supplydomain.AccountType, error) {
	deliveries, err := s.store.DeliveriesByOrderIDs([]uint{orderID})
	if err != nil {
		return nil, nil, nil, err
	}
	cardIDs := make([]uint, 0, len(deliveries))
	for _, delivery := range deliveries {
		cardIDs = append(cardIDs, delivery.CardSecretID)
	}
	rows, err := s.store.ItemsByCardSecretIDs(cardIDs)
	if err != nil {
		return nil, nil, nil, err
	}
	types, err := s.accountTypesOf(rows)
	if err != nil {
		return nil, nil, nil, err
	}
	items := make(map[uint]supplydomain.Item, len(rows))
	for _, item := range rows {
		items[item.ID] = item
	}
	return deliveries, items, types, nil
}

// AlertUndeliverable 通知管理员有凭据无法读取；日志与告警都不含凭据。
func (s *Service) AlertUndeliverable(cardSecretIDs []uint) {
	logger.Errorw("supply_credentials_unavailable", "card_secret_ids", cardSecretIDs)
	if s.alerts == nil {
		return
	}
	if err := s.alerts.NotifyCredentialsUnavailable(cardSecretIDs); err != nil {
		logger.Warnw("supply_credentials_alert_failed", "card_secret_ids", cardSecretIDs, "error", err)
	}
}

// openDelivered 逐个取出凭据；缺少记录、解密失败或内容为空都算失败，不返回部分结果。
func (s *Service) openDelivered(store supplycontract.OrderItemStore, cardSecretIDs []uint) ([]supplydomain.Item, []map[string]string, error) {
	rows, err := store.ItemsByCardSecretIDs(unique(cardSecretIDs))
	if err != nil {
		return nil, nil, err
	}
	byCard := make(map[uint]supplydomain.Item, len(rows))
	for _, item := range rows {
		byCard[*item.CardSecretID] = item
	}
	items := make([]supplydomain.Item, 0, len(cardSecretIDs))
	opened := make([]map[string]string, 0, len(cardSecretIDs))
	for _, id := range cardSecretIDs {
		item, ok := byCard[id]
		if !ok {
			return nil, nil, fmt.Errorf("%w: no item for card secret %d", supplycontract.ErrCredentialsUnavailable, id)
		}
		values, err := s.vault.openCredentials(item.CredentialCipher)
		if err != nil || len(values) == 0 {
			return nil, nil, fmt.Errorf("%w: item %d", supplycontract.ErrCredentialsUnavailable, item.ID)
		}
		items = append(items, item)
		opened = append(opened, values)
	}
	return items, opened, nil
}

func (s *Service) accountTypesOf(items []supplydomain.Item) (map[uint]supplydomain.AccountType, error) {
	ids := make([]uint, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.AccountTypeID)
	}
	rows, err := s.store.AccountTypesByIDs(unique(ids))
	if err != nil {
		return nil, err
	}
	types := make(map[uint]supplydomain.AccountType, len(rows))
	for _, row := range rows {
		types[row.ID] = row
	}
	for _, item := range items {
		if _, ok := types[item.AccountTypeID]; !ok {
			return nil, supplycontract.ErrAccountTypeNotFound
		}
	}
	return types, nil
}
