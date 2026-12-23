package application

import (
	"slices"
	"strconv"
	"strings"
	"time"

	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"

	cardsecretdomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
	productcontract "github.com/dujiao-next/internal/modules/catalog/product/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"

	"github.com/dujiao-next/internal/constants"
)

type manualStockSummary struct {
	BySKU           map[uint]int
	ByProductAll    map[uint]int
	ByLegacyProduct map[uint]int
}

func summarizeManualStockItems(items []orderdomain.OrderItem) manualStockSummary {
	result := manualStockSummary{
		BySKU:           make(map[uint]int),
		ByProductAll:    make(map[uint]int),
		ByLegacyProduct: make(map[uint]int),
	}
	for _, item := range items {
		if strings.TrimSpace(item.FulfillmentType) != constants.FulfillmentTypeManual {
			continue
		}
		if item.ProductID == 0 || item.Quantity <= 0 {
			continue
		}
		result.ByProductAll[item.ProductID] += item.Quantity
		if item.SKUID > 0 {
			result.BySKU[item.SKUID] += item.Quantity
			continue
		}
		result.ByLegacyProduct[item.ProductID] += item.Quantity
	}
	return result
}

func releaseManualStockByItems(productRepo productcontract.Repository, productSKURepo productcontract.SKURepository, items []orderdomain.OrderItem) error {
	var skuOp func(uint, int) (int64, error)
	if productSKURepo != nil {
		skuOp = productSKURepo.ReleaseManualStock
	}
	var productOp func(uint, int) (int64, error)
	if productRepo != nil {
		productOp = productRepo.ReleaseManualStock
	}
	return applyManualStockByItems(productRepo, productSKURepo, items, skuOp, productOp, false)
}

// reserveManualStockByItems 重新占用人工库存，库存不足时返回 ErrManualStockInsufficient。
// 用于重开已取消订单：取消时占用已释放，重开必须重新占用，否则后续消耗会扣掉其他待支付订单的占用。
func reserveManualStockByItems(productRepo productcontract.Repository, productSKURepo productcontract.SKURepository, items []orderdomain.OrderItem) error {
	var skuOp func(uint, int) (int64, error)
	if productSKURepo != nil {
		skuOp = productSKURepo.ReserveManualStock
	}
	var productOp func(uint, int) (int64, error)
	if productRepo != nil {
		productOp = productRepo.ReserveManualStock
	}
	return applyManualStockByItems(productRepo, productSKURepo, items, skuOp, productOp, true)
}

func ConsumeManualStockByItems(productRepo productcontract.Repository, productSKURepo productcontract.SKURepository, items []orderdomain.OrderItem) error {
	var skuOp func(uint, int) (int64, error)
	if productSKURepo != nil {
		skuOp = productSKURepo.ConsumeManualStock
	}
	var productOp func(uint, int) (int64, error)
	if productRepo != nil {
		productOp = productRepo.ConsumeManualStock
	}
	return applyManualStockByItems(productRepo, productSKURepo, items, skuOp, productOp, true)
}

func applyManualStockByItems(
	productRepo productcontract.Repository,
	productSKURepo productcontract.SKURepository,
	items []orderdomain.OrderItem,
	updateSKU func(uint, int) (int64, error),
	updateProduct func(uint, int) (int64, error),
	requireAffected bool,
) error {
	summary := summarizeManualStockItems(items)
	if productSKURepo != nil && updateSKU != nil {
		for skuID, quantity := range summary.BySKU {
			sku, err := productSKURepo.GetByID(skuID)
			if err != nil {
				return err
			}
			if sku == nil || sku.ManualStockTotal == constants.ManualStockUnlimited {
				continue
			}
			affected, err := updateSKU(skuID, quantity)
			if err != nil {
				return err
			}
			if requireAffected && affected != 1 {
				return ErrManualStockInsufficient
			}
		}
	}

	productSummary := summary.ByLegacyProduct
	if productSKURepo == nil {
		productSummary = summary.ByProductAll
	}
	if productRepo == nil || updateProduct == nil {
		return nil
	}
	for productID, quantity := range productSummary {
		product, err := productRepo.GetByID(strconv.FormatUint(uint64(productID), 10))
		if err != nil {
			return err
		}
		if product == nil || product.ManualStockTotal == constants.ManualStockUnlimited {
			continue
		}
		affected, err := updateProduct(productID, quantity)
		if err != nil {
			return err
		}
		if requireAffected && affected != 1 {
			return ErrManualStockInsufficient
		}
	}
	return nil
}

// AccountSKUReader 判断哪些 SKU 按成品号销售。
type AccountSKUReader interface {
	AccountSKUIDs(skuIDs []uint) ([]uint, error)
}

// SecretsMatchItem 确认取到的库存与订单项同类：成品号订单只能交付成品号，普通卡密订单只能交付普通卡密。
// SKU 在下单后改变用途时，宁可按库存不足处理，也不能交付另一类内容。
func SecretsMatchItem(item orderdomain.OrderItem, secrets []cardsecretdomain.Secret) bool {
	for _, secret := range secrets {
		if (secret.Kind == cardsecretdomain.KindAccount) != item.IsAccount {
			return false
		}
	}
	return true
}

// releaseReservedSecrets 释放订单占用的自动发货库存；待下架或已临期的成品号在同一事务内直接下架。
func releaseReservedSecrets(tx ordercontract.Transaction, orderID uint, now time.Time) error {
	withdrawn, err := tx.CardSecrets().ReleaseByOrder(orderID)
	if err != nil || len(withdrawn) == 0 {
		return err
	}
	return tx.AccountItems().CloseWithdrawn(withdrawn, now)
}

// ReleaseRefundedAccounts 在订单全额退款时放回还没有交付的成品号，父订单会处理全部子订单。
// 已交付的号保持已售；普通卡密不在这里处理。
func ReleaseRefundedAccounts(tx ordercontract.Transaction, orderID uint, now time.Time) error {
	order, err := tx.Orders().GetByID(orderID)
	if err != nil {
		return err
	}
	if order == nil {
		return ErrOrderNotFound
	}
	for _, refunded := range append(order.Children, *order) {
		if !hasAccountItem(refunded.Items) {
			continue
		}
		if err := tx.AccountItems().ResolveHold(refunded.ID, supplydomain.HoldResolutionRefunded, now); err != nil {
			return err
		}
		withdrawn, err := tx.CardSecrets().ReleaseAccountsByOrder(refunded.ID)
		if err != nil {
			return err
		}
		if len(withdrawn) == 0 {
			continue
		}
		if err := tx.AccountItems().CloseWithdrawn(withdrawn, now); err != nil {
			return err
		}
	}
	return nil
}

// EnsureNoDeliveredAccounts 拒绝从原有退款入口处理已交付的成品号：那样会绕过逐号退款与供应商应结。
// orderID 必须已在事务内锁定；父订单会先锁定含成品号的子订单，与正在进行的交付互斥。
func EnsureNoDeliveredAccounts(tx ordercontract.Transaction, orderID uint) error {
	order, err := tx.Orders().GetByID(orderID)
	if err != nil {
		return err
	}
	if order == nil {
		return ErrOrderNotFound
	}
	var accountOrders []uint
	for _, candidate := range append([]orderdomain.Order{*order}, order.Children...) {
		if hasAccountItem(candidate.Items) {
			accountOrders = append(accountOrders, candidate.ID)
		}
	}
	if len(accountOrders) == 0 {
		return nil
	}
	slices.Sort(accountOrders)
	// 已有交付时直接拒绝，不去锁子订单：售后退款先锁子订单再锁父订单，反向等待会互相卡住。
	if err := rejectDelivered(tx, accountOrders); err != nil {
		return err
	}
	for _, id := range accountOrders {
		if id == orderID {
			continue
		}
		if _, err := tx.Orders().GetByIDForUpdate(id); err != nil {
			return err
		}
	}
	return rejectDelivered(tx, accountOrders)
}

func rejectDelivered(tx ordercontract.Transaction, orderIDs []uint) error {
	delivered, err := tx.AccountItems().DeliveriesByOrderIDs(orderIDs)
	if err != nil {
		return err
	}
	if len(delivered) > 0 {
		return ErrAccountAfterSaleRequired
	}
	return nil
}

// lockWithoutDeliveredAccounts 锁定订单后再检查是否含已交付的成品号。
func lockWithoutDeliveredAccounts(tx ordercontract.Transaction, orderID uint) error {
	if _, err := tx.Orders().GetByIDForUpdate(orderID); err != nil {
		return err
	}
	return EnsureNoDeliveredAccounts(tx, orderID)
}

func (s *OrderService) isAccountSKU(skuID uint) (bool, error) {
	if s.accountSKUs == nil {
		return false, nil
	}
	ids, err := s.accountSKUs.AccountSKUIDs([]uint{skuID})
	return len(ids) > 0, err
}

func hasAccountItem(items []orderdomain.OrderItem) bool {
	for _, item := range items {
		if item.IsAccount {
			return true
		}
	}
	return false
}
