package application

import (
	"errors"
	"fmt"

	cardsecretdomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
)

const maintenanceBatch = 100

// PublishItem 把一个升级前已通过、还没有上架的成品号上架。
func (s *Service) PublishItem(id uint) error {
	item, err := s.itemByID(id)
	if err != nil {
		return err
	}
	if item.Status != supplydomain.ItemStatusApproved || item.CardSecretID != nil {
		return supplycontract.ErrItemState
	}
	return s.saveListed(*item)
}

// saveListed 在同一事务内保存成品号并生成可售卡密行。先占住供应商与 SKU，再检查，最后写入。
func (s *Service) saveListed(item supplydomain.Item) error {
	labels, err := s.loadLabels([]uint{item.ProductID}, []uint{item.SKUID})
	if err != nil {
		return err
	}
	if !labels.acceptsSupply(item.ProductID, item.SKUID) {
		return supplycontract.ErrSpecTargetInvalid
	}
	return s.store.WithinTransaction(func(tx supplycontract.Store) error {
		active, err := tx.LockActiveSupplier(item.SupplierID)
		if err != nil {
			return err
		}
		if !active {
			return supplycontract.ErrSupplierDisabled
		}
		banned, err := tx.BannedIdentities([]string{item.LoginAccountHash, item.PrimaryEmailHash})
		if err != nil {
			return err
		}
		if len(banned) > 0 {
			return supplycontract.ErrIdentityBanned
		}
		if err := reserveSKU(tx, item.SKUID); err != nil {
			return err
		}
		days, err := delistDaysOf(tx, item.SKUID)
		if err != nil {
			return err
		}
		now := s.now()
		saleEndsAt := item.SaleEndsAt(days)
		if !saleEndsAt.After(now) {
			return supplycontract.ErrItemExpiring
		}
		cards := []cardsecretdomain.Secret{{
			ProductID: item.ProductID, SKUID: item.SKUID, Secret: item.CardReference(),
			Kind: cardsecretdomain.KindAccount, Status: cardsecretdomain.StatusAvailable,
			SaleEndsAt: &saleEndsAt, CreatedAt: now, UpdatedAt: now,
		}}
		if err := tx.CardSecrets().CreateBatch(cards); err != nil {
			return fmt.Errorf("create account stock: %w", err)
		}
		if cards[0].ID == 0 {
			return errors.New("supply: card secret id missing after insert")
		}
		listed := item
		listed.CardSecretID = &cards[0].ID
		saved, err := tx.UpdateItem(listed)
		if err != nil {
			return fmt.Errorf("link account stock: %w", err)
		}
		if !saved {
			return supplycontract.ErrItemChanged
		}
		return nil
	})
}

// reserveSKU 占住 SKU 行并确认上面没有普通卡密。
func reserveSKU(tx supplycontract.Store, skuID uint) error {
	exists, err := tx.LockSKU(skuID)
	if err != nil {
		return err
	}
	if !exists {
		return supplycontract.ErrSpecTargetInvalid
	}
	plain, err := tx.CardSecrets().CountPlainStock(skuID)
	if err != nil {
		return err
	}
	if plain > 0 {
		return supplycontract.ErrSKUHasCardStock
	}
	return nil
}

func delistDaysOf(store supplycontract.Store, skuID uint) (int, error) {
	spec, err := store.SpecBySKU(skuID)
	if err != nil {
		return 0, err
	}
	if spec == nil {
		return supplydomain.DefaultDelistDays, nil
	}
	return spec.DelistBeforeDays(), nil
}

// delist 下架范围内的未售成品号：没有被占用的直接撤下，被待支付或待交付订单占用的记为待下架，已售的不动。
// 调用方必须已经占住供应商行；先锁卡密行再改成品号，与订单释放占用的顺序一致。
func delist(tx supplycontract.Store, scope supplycontract.DelistScope, delisting supplycontract.Delisting) (supplycontract.DelistResult, error) {
	items, err := tx.UnsoldItems(scope)
	if err != nil {
		return supplycontract.DelistResult{}, err
	}
	cardIDs := make([]uint, 0, len(items))
	for _, item := range items {
		if item.CardSecretID != nil {
			cardIDs = append(cardIDs, *item.CardSecretID)
		}
	}
	cards, err := lockCards(tx, cardIDs)
	if err != nil {
		return supplycontract.DelistResult{}, err
	}
	var closing, pending, withdrawing, requesting []uint
	for _, item := range items {
		if item.CardSecretID == nil {
			closing = append(closing, item.ID)
			continue
		}
		card, ok := cards[*item.CardSecretID]
		switch {
		case ok && card.Status == cardsecretdomain.StatusUsed:
		case ok && card.DeletedAt == nil && card.Status == cardsecretdomain.StatusReserved:
			pending = append(pending, item.ID)
			requesting = append(requesting, card.ID)
		default:
			closing = append(closing, item.ID)
			withdrawing = append(withdrawing, *item.CardSecretID)
		}
	}
	stock := tx.CardSecrets()
	if _, err := stock.WithdrawAvailable(withdrawing, delisting.At); err != nil {
		return supplycontract.DelistResult{}, err
	}
	if err := stock.RequestWithdraw(requesting, delisting.At); err != nil {
		return supplycontract.DelistResult{}, err
	}
	if err := tx.CloseItems(closing, delisting); err != nil {
		return supplycontract.DelistResult{}, err
	}
	if err := tx.MarkDelisting(pending, delisting); err != nil {
		return supplycontract.DelistResult{}, err
	}
	return supplycontract.DelistResult{Delisted: len(closing), Pending: len(pending)}, nil
}

func lockCards(tx supplycontract.Store, ids []uint) (map[uint]cardsecretdomain.Secret, error) {
	cards := make(map[uint]cardsecretdomain.Secret, len(ids))
	for start := 0; start < len(ids); start += maintenanceBatch {
		rows, err := tx.CardSecrets().LockByIDs(ids[start:min(start+maintenanceBatch, len(ids))])
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			cards[row.ID] = row
		}
	}
	return cards, nil
}

// delistLocked 占住供应商行后下架。
func (s *Service) delistLocked(supplierID uint, scope supplycontract.DelistScope, adminID uint, reason string) (supplycontract.DelistResult, error) {
	var result supplycontract.DelistResult
	err := s.store.WithinTransaction(func(tx supplycontract.Store) error {
		if err := tx.LockSupplier(supplierID); err != nil {
			return err
		}
		var err error
		result, err = delist(tx, scope, supplycontract.Delisting{AdminID: adminID, Reason: reason, At: s.now()})
		return err
	})
	return result, err
}

// MaintenanceReport 汇总一轮维护处理的数量。
type MaintenanceReport struct {
	Expired int
	Purged  int
}

// RunMaintenance 由 worker 周期调用：下架临期的号、关闭卡密行已撤下的号、清除保留期已满的凭据。
// 每一步都可以重复执行；某一步出错不影响其余步骤。
func (s *Service) RunMaintenance() (MaintenanceReport, error) {
	listed, listedErr := s.delistExpiredStock()
	unlisted, unlistedErr := s.delistExpiredUnlisted()
	settleErr := s.settleWithdrawn()
	purged, purgeErr := s.purgeClosed()
	return MaintenanceReport{Expired: listed + unlisted, Purged: purged},
		errors.Join(listedErr, unlistedErr, settleErr, purgeErr)
}

func (s *Service) delistExpiredStock() (int, error) {
	total := 0
	for {
		found, withdrawn := 0, 0
		err := s.store.WithinTransaction(func(tx supplycontract.Store) error {
			now := s.now()
			ids, err := tx.CardSecrets().ListSaleEnded(now, maintenanceBatch)
			if err != nil {
				return err
			}
			found = len(ids)
			// 条件更新：读取之后被订单占用的行不会被撤下，订单释放时再处理。
			closed, err := tx.CardSecrets().WithdrawAvailable(ids, now)
			if err != nil {
				return err
			}
			withdrawn = len(closed)
			return tx.CloseWithdrawn(closed, now)
		})
		if err != nil {
			return total, fmt.Errorf("delist expired stock: %w", err)
		}
		total += withdrawn
		if found < maintenanceBatch || withdrawn == 0 {
			return total, nil
		}
	}
}

func (s *Service) delistExpiredUnlisted() (int, error) {
	total := 0
	days := make(map[uint]int)
	for afterID := uint(0); ; {
		items, err := s.store.UnlistedItems(afterID, maintenanceBatch)
		if err != nil {
			return total, fmt.Errorf("list unlisted items: %w", err)
		}
		for _, item := range items {
			afterID = item.ID
			if _, ok := days[item.SKUID]; !ok {
				if days[item.SKUID], err = delistDaysOf(s.store, item.SKUID); err != nil {
					return total, err
				}
			}
			if item.SaleEndsAt(days[item.SKUID]).After(s.now()) {
				continue
			}
			result, err := s.delistLocked(item.SupplierID, supplycontract.DelistScope{ItemID: item.ID}, 0, supplydomain.ReasonExpiring)
			if err != nil {
				return total, fmt.Errorf("delist expired item: %w", err)
			}
			total += result.Delisted
		}
		if len(items) < maintenanceBatch {
			return total, nil
		}
	}
}

// settleWithdrawn 关闭卡密行在本模块之外被撤下的号，例如商品被删除。
func (s *Service) settleWithdrawn() error {
	for {
		ids, err := s.store.WithdrawnCardSecretIDs(maintenanceBatch)
		if err != nil {
			return fmt.Errorf("list withdrawn stock: %w", err)
		}
		if err := s.store.WithinTransaction(func(tx supplycontract.Store) error {
			return tx.CloseWithdrawn(ids, s.now())
		}); err != nil {
			return fmt.Errorf("close withdrawn items: %w", err)
		}
		if len(ids) < maintenanceBatch {
			return nil
		}
	}
}

func (s *Service) purgeClosed() (int, error) {
	total := 0
	for {
		now := s.now()
		items, err := s.store.PurgeableItems(now.Add(-supplydomain.CredentialRetention), maintenanceBatch)
		if err != nil {
			return total, fmt.Errorf("list purgeable items: %w", err)
		}
		purged := 0
		for _, item := range items {
			err := s.store.WithinTransaction(func(tx supplycontract.Store) error {
				done, err := tx.PurgeItem(item, now)
				if done {
					purged++
				}
				return err
			})
			if err != nil {
				return total + purged, fmt.Errorf("purge item: %w", err)
			}
		}
		total += purged
		if len(items) < maintenanceBatch || purged == 0 {
			return total, nil
		}
	}
}

// saleStatuses 按卡密行推导一组成品号的售卖状态。
func (s *Service) saleStatuses(items []supplydomain.Item) (map[uint]string, error) {
	cardIDs := make([]uint, 0, len(items))
	for _, item := range items {
		if item.CardSecretID != nil {
			cardIDs = append(cardIDs, *item.CardSecretID)
		}
	}
	rows, err := s.cards.ListByIDsWithDeleted(unique(cardIDs))
	if err != nil {
		return nil, err
	}
	cards := make(map[uint]*cardsecretdomain.Secret, len(rows))
	for i := range rows {
		cards[rows[i].ID] = &rows[i]
	}
	now := s.now()
	statuses := make(map[uint]string, len(items))
	for _, item := range items {
		var card *cardsecretdomain.Secret
		if item.CardSecretID != nil {
			card = cards[*item.CardSecretID]
		}
		statuses[item.ID] = supplydomain.SaleStatusOf(item, card, now)
	}
	return statuses, nil
}

func (s *Service) saleStatusOf(item supplydomain.Item) (string, error) {
	statuses, err := s.saleStatuses([]supplydomain.Item{item})
	return statuses[item.ID], err
}

// applyDelistDays 在规格的临期天数变化后，重算该 SKU 未售出行的可售截止时间。
func applyDelistDays(tx supplycontract.Store, skuID uint, days int) error {
	items, err := tx.ListedItemsBySKU(skuID)
	if err != nil {
		return err
	}
	for _, item := range items {
		if err := tx.CardSecrets().SetSaleEndsAt(*item.CardSecretID, item.SaleEndsAt(days)); err != nil {
			return err
		}
	}
	return nil
}
