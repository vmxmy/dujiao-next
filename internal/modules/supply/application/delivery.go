package application

import (
	"fmt"

	"github.com/dujiao-next/internal/logger"
	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
)

// EnsureDeliverable 在交付事务内确认每个号的凭据都能解密；任何一个失败都不能交付。
func (s *Service) EnsureDeliverable(items supplycontract.OrderItemStore, cardSecretIDs []uint) error {
	_, _, err := s.openDelivered(items, cardSecretIDs)
	return err
}

// DeliveredAccounts 返回已交付成品号的凭据，按 cardSecretIDs 的顺序排列。调用方必须先确认订单归属。
func (s *Service) DeliveredAccounts(cardSecretIDs []uint) ([]supplycontract.DeliveredAccount, error) {
	items, opened, err := s.openDelivered(s.store, cardSecretIDs)
	if err != nil {
		s.AlertUndeliverable(cardSecretIDs)
		return nil, err
	}
	types, err := s.accountTypesOf(items)
	if err != nil {
		return nil, err
	}
	accounts := make([]supplycontract.DeliveredAccount, 0, len(items))
	for i, item := range items {
		accountType := types[item.AccountTypeID]
		fields := make([]supplycontract.DeliveredField, 0, len(accountType.Fields))
		for _, field := range accountType.Fields {
			if value := opened[i][field.Key]; value != "" {
				fields = append(fields, supplycontract.DeliveredField{
					Key: field.Key, Type: field.Type, Labels: field.Labels, Value: value,
					Sensitive: field.Mask == supplydomain.MaskFull,
				})
			}
		}
		accounts = append(accounts, supplycontract.DeliveredAccount{
			Reference: *item.CardSecretID, AccountType: accountType.Name, Fields: fields,
		})
	}
	return accounts, nil
}

// MaskedAccounts 返回已交付成品号的打码内容，供后台订单页使用。
func (s *Service) MaskedAccounts(cardSecretIDs []uint) ([]supplycontract.MaskedAccount, error) {
	items, err := s.store.ItemsByCardSecretIDs(unique(cardSecretIDs))
	if err != nil {
		return nil, err
	}
	types, err := s.accountTypesOf(items)
	if err != nil {
		return nil, err
	}
	accounts := make([]supplycontract.MaskedAccount, 0, len(items))
	for _, item := range items {
		accountType := types[item.AccountTypeID]
		fields := make([]supplycontract.MaskedField, 0, len(accountType.Fields))
		for _, field := range accountType.Fields {
			if value := item.MaskedFields[field.Key]; value != "" {
				fields = append(fields, supplycontract.MaskedField{Key: field.Key, Labels: field.Labels, Value: value})
			}
		}
		accounts = append(accounts, supplycontract.MaskedAccount{
			Reference: *item.CardSecretID, ItemID: item.ID, AccountType: accountType.Name, Fields: fields,
		})
	}
	return accounts, nil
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
