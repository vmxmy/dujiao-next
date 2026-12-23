package aftersale

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dujiao-next/internal/logger"
	cardsecretcontract "github.com/dujiao-next/internal/modules/cardsecret/contract"
	cardsecretdomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	"github.com/dujiao-next/internal/modules/supply/application/settlement"
	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
	"github.com/dujiao-next/internal/shared/money"
)

// replacePickAttempts 是并发下单抢走候选库存时重新挑选的次数。
const replacePickAttempts = 3

// Orders 是售后需要的订单端口。
type Orders interface {
	GetByIDs(ids []uint) ([]orderdomain.Order, error)
	ListAdmin(filter ordercontract.ListFilter) ([]orderdomain.Order, int64, error)
	WithinTransaction(fn func(ordercontract.Transaction) error) error
}

// Refunder 沿用订单模块的退款能力退回一个号的实付金额。
type Refunder interface {
	RefundAccount(
		orderID uint, remark string,
		prepare func(tx ordercontract.Transaction) (money.Amount, error),
		settle func(tx ordercontract.Transaction, refunded money.Amount, recordID *uint) error,
	) error
	Refundable(orderID uint) (money.Amount, error)
}

// Accounts 是供货服务提供的凭据检查、证明文件加密与打码摘要。
type Accounts interface {
	EnsureDeliverable(store supplycontract.OrderItemStore, cardSecretIDs []uint) ([]supplydomain.Item, error)
	AlertUndeliverable(cardSecretIDs []uint)
	SealProof(content []byte) (string, []byte, error)
	OpenProof(contentType string, sealed []byte) (*supplycontract.ProofContent, error)
	ItemSummaries(itemIDs []uint) (map[uint]supplycontract.ItemSummary, error)
}

// StockCounter 统计可用于换号的库存。
type StockCounter interface {
	CountAvailable(productID, skuID uint) (int64, error)
}

// Notifier 在处理完成后通知买家；内容只含订单链接，不含凭据。
type Notifier interface {
	NotifyReplaced(orderID uint) error
	NotifyRefunded(orderID, refundRecordID uint) error
}

// Dependencies 是售后服务的装配依赖。
type Dependencies struct {
	Store    supplycontract.Store
	Orders   Orders
	Refunds  Refunder
	Accounts Accounts
	Stock    StockCounter
	Notifier Notifier
	Now      func() time.Time
}

// Service 处理成品号的售后登记、换号、退款与驳回。
type Service struct {
	store    supplycontract.Store
	orders   Orders
	refunds  Refunder
	accounts Accounts
	stock    StockCounter
	notifier Notifier
	clock    func() time.Time
}

func NewService(deps Dependencies) *Service {
	clock := deps.Now
	if clock == nil {
		clock = time.Now
	}
	return &Service{
		store: deps.Store, orders: deps.Orders, refunds: deps.Refunds, accounts: deps.Accounts,
		stock: deps.Stock, notifier: deps.Notifier, clock: clock,
	}
}

func (s *Service) now() time.Time { return s.clock().UTC() }

// RegisterInput 是客服对订单中某一个号的售后登记。
type RegisterInput struct {
	DeliveryID     uint
	FirstContactAt time.Time
	Reason         string
	Screenshots    [][]byte
	AdminID        uint
}

// Register 登记售后。质保内的登记会收回已经生成的应结：未付作废，已付记为欠款。
func (s *Service) Register(input RegisterInput) (uint, error) {
	reason, err := requireText(input.Reason)
	if err != nil {
		return 0, err
	}
	screenshots, err := s.seal(input.Screenshots)
	if err != nil {
		return 0, err
	}
	found, err := s.deliveryByID(input.DeliveryID)
	if err != nil {
		return 0, err
	}
	now := s.now()
	contactAt := input.FirstContactAt.UTC()
	if contactAt.Before(found.DeliveredAt) || contactAt.After(now) {
		return 0, supplycontract.ErrContactTimeInvalid
	}
	afterSale := supplydomain.AfterSale{
		DeliveryID: found.ID, OpenDeliveryID: &found.ID, OrderID: found.OrderID, ItemID: found.ItemID,
		FirstContactAt: contactAt, InWarranty: found.InWarranty(contactAt), Reason: reason,
		Status: supplydomain.AfterSaleStatusOpen, CreatedBy: input.AdminID, CreatedAt: now,
	}
	err = s.store.WithinTransaction(func(tx supplycontract.Store) error {
		// 先占住供应商行：应结生成、付款登记与违规标记都要先取得它，因此不会与登记交错。
		if err := tx.LockSupplier(found.SupplierID); err != nil {
			return err
		}
		delivery, err := tx.LockDelivery(found.ID)
		if err != nil {
			return err
		}
		if delivery == nil || delivery.Status != supplydomain.DeliveryStatusActive {
			return supplycontract.ErrDeliveryClosed
		}
		if err := tx.CreateAfterSale(&afterSale); err != nil {
			return err
		}
		for i := range screenshots {
			screenshots[i].AfterSaleID, screenshots[i].CreatedAt = afterSale.ID, now
		}
		if err := tx.CreateScreenshots(screenshots); err != nil {
			return err
		}
		if !afterSale.InWarranty {
			return nil
		}
		_, err = settlement.Withdraw(tx, delivery.ID, withdrawalOf(afterSale, input.AdminID, now))
		return err
	})
	if err != nil {
		return 0, err
	}
	return afterSale.ID, nil
}

// Replace 为质保内的号换一个同规格的可售库存。每个原始号最多换一次，换上的号重新计质保。
func (s *Service) Replace(id, adminID uint, rawNote string) error {
	note, err := requireText(rawNote)
	if err != nil {
		return err
	}
	var orderID uint
	var picked []uint
	err = s.orders.WithinTransaction(func(tx ordercontract.Transaction) error {
		store := tx.AccountItems()
		afterSale, delivery, err := lockOpen(store, id)
		if err != nil {
			return err
		}
		if !afterSale.InWarranty {
			return supplycontract.ErrReplaceOutOfWarranty
		}
		if delivery.ReplacesID != nil {
			return supplycontract.ErrReplaceLimit
		}
		item, err := store.ItemByID(delivery.ItemID)
		if err != nil {
			return err
		}
		if item == nil {
			return supplycontract.ErrItemNotFound
		}
		now := s.now()
		cardID, err := takeReplacement(tx.CardSecrets(), *item, delivery.OrderID, now)
		if err != nil {
			return err
		}
		picked = []uint{cardID}
		items, err := s.accounts.EnsureDeliverable(store, picked)
		if err != nil {
			return err
		}
		closed, err := store.CloseDelivery(delivery.ID, supplydomain.DeliveryStatusReplaced, "", now)
		if err != nil {
			return err
		}
		if !closed {
			return supplycontract.ErrDeliveryClosed
		}
		replacement := []supplydomain.Delivery{{
			OrderID: delivery.OrderID, ItemID: items[0].ID, CardSecretID: cardID, SupplierID: items[0].SupplierID,
			PaidAmount: delivery.PaidAmount, Status: supplydomain.DeliveryStatusActive, DeliveredAt: now,
			ReplacesID: &delivery.ID, CreatedAt: now, UpdatedAt: now,
		}}
		if err := store.CreateDeliveries(replacement); err != nil {
			return err
		}
		orderID = delivery.OrderID
		resolved := resolvedBy(*afterSale, supplydomain.AfterSaleStatusReplaced, note, adminID, now)
		resolved.ReplacementDeliveryID = &replacement[0].ID
		return resolve(store, resolved)
	})
	if err != nil {
		if errors.Is(err, supplycontract.ErrCredentialsUnavailable) {
			s.accounts.AlertUndeliverable(picked)
		}
		return err
	}
	if err := s.notifier.NotifyReplaced(orderID); err != nil {
		logger.Warnw("account_replaced_notify_failed", "order_id", orderID, "after_sale_id", id, "error", err)
	}
	return nil
}

// Refund 退回这个号的实付金额。kind 必须与是否在质保内一致：质保内为质保退款，质保外为客情退款。
func (s *Service) Refund(id, adminID uint, kind, rawNote string) error {
	note, err := requireText(rawNote)
	if err != nil {
		return err
	}
	found, err := s.afterSaleByID(id)
	if err != nil {
		return err
	}
	var afterSale *supplydomain.AfterSale
	var recordID *uint
	err = s.refunds.RefundAccount(found.OrderID, fmt.Sprintf("成品号售后 #%d", id),
		func(tx ordercontract.Transaction) (money.Amount, error) {
			var delivery *supplydomain.Delivery
			afterSale, delivery, err = lockOpen(tx.AccountItems(), id)
			if err != nil {
				return money.Amount{}, err
			}
			if kind != refundKind(*afterSale) {
				return money.Amount{}, supplycontract.ErrRefundKindMismatch
			}
			return delivery.PaidAmount, nil
		},
		func(tx ordercontract.Transaction, refunded money.Amount, record *uint) error {
			store := tx.AccountItems()
			now := s.now()
			closed, err := store.CloseDelivery(afterSale.DeliveryID, supplydomain.DeliveryStatusRefunded, kind, now)
			if err != nil {
				return err
			}
			if !closed {
				return supplycontract.ErrDeliveryClosed
			}
			recordID = record
			resolved := resolvedBy(*afterSale, supplydomain.AfterSaleStatusRefunded, note, adminID, now)
			resolved.RefundKind, resolved.RefundAmount, resolved.RefundRecordID = kind, &refunded, record
			return resolve(store, resolved)
		})
	if err != nil {
		return err
	}
	if recordID != nil {
		if err := s.notifier.NotifyRefunded(found.OrderID, *recordID); err != nil {
			logger.Warnw("account_refunded_notify_failed", "order_id", found.OrderID, "after_sale_id", id, "error", err)
		}
	}
	return nil
}

// Reject 驳回一次不成立的售后，买家继续使用原来的号；因这次登记收回的应结随之恢复。
func (s *Service) Reject(id, adminID uint, rawNote string) error {
	note, err := requireText(rawNote)
	if err != nil {
		return err
	}
	found, err := s.afterSaleByID(id)
	if err != nil {
		return err
	}
	delivery, err := s.deliveryByID(found.DeliveryID)
	if err != nil {
		return err
	}
	return s.store.WithinTransaction(func(tx supplycontract.Store) error {
		if err := tx.LockSupplier(delivery.SupplierID); err != nil {
			return err
		}
		afterSale, locked, err := lockOpen(tx, id)
		if err != nil {
			return err
		}
		now := s.now()
		if err := resolve(tx, resolvedBy(*afterSale, supplydomain.AfterSaleStatusRejected, note, adminID, now)); err != nil {
			return err
		}
		if !afterSale.InWarranty {
			return nil
		}
		return settlement.Restore(tx, *locked, withdrawalOf(*afterSale, adminID, now))
	})
}

// lockOpen 锁定售后对应的交付，再确认售后仍在处理中、该号仍有效。
func lockOpen(store supplycontract.Store, id uint) (*supplydomain.AfterSale, *supplydomain.Delivery, error) {
	afterSale, err := store.AfterSaleByID(id)
	if err != nil {
		return nil, nil, err
	}
	if afterSale == nil {
		return nil, nil, supplycontract.ErrAfterSaleNotFound
	}
	delivery, err := store.LockDelivery(afterSale.DeliveryID)
	if err != nil {
		return nil, nil, err
	}
	if delivery == nil {
		return nil, nil, supplycontract.ErrDeliveryNotFound
	}
	// 等锁期间售后可能已被另一个请求处理完，必须在取得锁之后重新读取。
	if afterSale, err = store.AfterSaleByID(id); err != nil {
		return nil, nil, err
	}
	if afterSale == nil || afterSale.OpenDeliveryID == nil {
		return nil, nil, supplycontract.ErrAfterSaleClosed
	}
	if delivery.Status != supplydomain.DeliveryStatusActive {
		return nil, nil, supplycontract.ErrDeliveryClosed
	}
	return afterSale, delivery, nil
}

// takeReplacement 从同一规格的可售库存取一个号并直接标为该订单已用，与下单使用相同的行锁和条件更新。
func takeReplacement(stock cardsecretcontract.Repository, item supplydomain.Item, orderID uint, now time.Time) (uint, error) {
	for range replacePickAttempts {
		rows, err := stock.ListAvailableByProductForUpdate(item.ProductID, item.SKUID, 1)
		if err != nil {
			return 0, err
		}
		if len(rows) > 0 && rows[0].Kind == cardsecretdomain.KindAccount {
			used, err := stock.MarkUsed([]uint{rows[0].ID}, orderID, now)
			if err != nil {
				return 0, err
			}
			if used == 1 {
				return rows[0].ID, nil
			}
		}
		// 等锁期间候选行被别的订单取走时查询会返回空：还有库存就重新挑选，不能误报无货。
		left, err := stock.CountAvailable(item.ProductID, item.SKUID)
		if err != nil {
			return 0, err
		}
		if left == 0 {
			break
		}
	}
	return 0, supplycontract.ErrReplaceOutOfStock
}

func (s *Service) seal(contents [][]byte) ([]supplydomain.Screenshot, error) {
	if len(contents) == 0 {
		return nil, supplycontract.ErrScreenshotRequired
	}
	if len(contents) > supplydomain.MaxScreenshots {
		return nil, supplycontract.ErrScreenshotTooMany
	}
	screenshots := make([]supplydomain.Screenshot, 0, len(contents))
	for _, content := range contents {
		contentType, sealed, err := s.accounts.SealProof(content)
		if err != nil {
			return nil, err
		}
		screenshots = append(screenshots, supplydomain.Screenshot{ContentType: contentType, Size: len(content), ContentCipher: sealed})
	}
	return screenshots, nil
}

func resolvedBy(afterSale supplydomain.AfterSale, status, note string, adminID uint, at time.Time) supplydomain.AfterSale {
	afterSale.Status, afterSale.Resolution, afterSale.ResolvedBy, afterSale.ResolvedAt = status, note, &adminID, &at
	return afterSale
}

func resolve(store supplycontract.AfterSaleStore, afterSale supplydomain.AfterSale) error {
	resolved, err := store.ResolveAfterSale(afterSale)
	if err != nil {
		return err
	}
	if !resolved {
		return supplycontract.ErrAfterSaleClosed
	}
	return nil
}

func withdrawalOf(afterSale supplydomain.AfterSale, adminID uint, at time.Time) settlement.Withdrawal {
	return settlement.Withdrawal{
		Cause: supplydomain.CauseAfterSale, Reason: fmt.Sprintf("after-sale #%d", afterSale.ID), AdminID: adminID, At: at,
	}
}

func refundKind(afterSale supplydomain.AfterSale) string {
	if afterSale.InWarranty {
		return supplydomain.RefundKindWarranty
	}
	return supplydomain.RefundKindGoodwill
}

func (s *Service) deliveryByID(id uint) (*supplydomain.Delivery, error) {
	delivery, err := s.store.DeliveryByID(id)
	if err != nil {
		return nil, err
	}
	if delivery == nil {
		return nil, supplycontract.ErrDeliveryNotFound
	}
	return delivery, nil
}

func (s *Service) afterSaleByID(id uint) (*supplydomain.AfterSale, error) {
	afterSale, err := s.store.AfterSaleByID(id)
	if err != nil {
		return nil, err
	}
	if afterSale == nil {
		return nil, supplycontract.ErrAfterSaleNotFound
	}
	return afterSale, nil
}

func requireText(raw string) (string, error) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return "", supplycontract.ErrReasonRequired
	}
	if utf8.RuneCountInString(text) > supplydomain.MaxReasonLength {
		return "", supplycontract.ErrReasonTooLong
	}
	return text, nil
}
