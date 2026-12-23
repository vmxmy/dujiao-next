package refund

import (
	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	"github.com/dujiao-next/internal/shared/money"

	"github.com/shopspring/decimal"
)

// RefundAccount 在一个事务内退回订单中一个成品号的实付金额：注册用户退到余额，游客登记为线下退款。
// prepare 在订单锁定后、动账前执行，负责锁定该号并给出金额；settle 在动账后、提交前写入售后结果。
// 实际退款不超过订单剩余可退金额；为 0 时不动账，recordID 为空。
func (s *Service) RefundAccount(
	orderID uint, remark string,
	prepare func(tx ordercontract.Transaction) (money.Amount, error),
	settle func(tx ordercontract.Transaction, refunded money.Amount, recordID *uint) error,
) error {
	config, err := s.refundConfig()
	if err != nil {
		return err
	}
	return s.orderStore.WithinTransaction(func(tx ordercontract.Transaction) error {
		order, err := tx.Orders().GetByIDForUpdate(orderID)
		if err != nil {
			return err
		}
		if order == nil {
			return ErrOrderNotFound
		}
		requested, err := prepare(tx)
		if err != nil {
			return err
		}
		refundable, err := refundableAmount(tx.Orders(), *order)
		if err != nil {
			return err
		}
		amount := decimal.Min(requested.Decimal, refundable)
		if !amount.IsPositive() {
			return settle(tx, money.FromDecimal(decimal.Zero), nil)
		}
		var record *orderdomain.OrderRefundRecord
		if order.UserID > 0 {
			_, record, err = s.refundToWalletInTx(tx, *order, amount, remark, config)
		} else {
			record, err = s.refundManuallyInTx(tx, *order, amount, remark, config, noPaymentFee, false)
		}
		if err != nil {
			return err
		}
		return settle(tx, money.FromDecimal(amount), &record.ID)
	})
}

// Refundable 返回订单还能退的金额，供售后页面预览。
func (s *Service) Refundable(orderID uint) (money.Amount, error) {
	order, err := s.orderStore.GetByID(orderID)
	if err != nil {
		return money.Amount{}, err
	}
	if order == nil {
		return money.Amount{}, ErrOrderNotFound
	}
	amount, err := remainingAmount(*order, s.orderStore.GetByID)
	return money.FromDecimal(amount), err
}

func refundableAmount(orders ordercontract.Store, order orderdomain.Order) (decimal.Decimal, error) {
	return remainingAmount(order, orders.GetByIDForUpdate)
}

// remainingAmount 取子订单与父订单剩余可退金额中较小的一个。
func remainingAmount(order orderdomain.Order, load func(id uint) (*orderdomain.Order, error)) (decimal.Decimal, error) {
	remaining := order.TotalAmount.Sub(order.RefundedAmount.Decimal)
	if order.ParentID != nil {
		parent, err := load(*order.ParentID)
		if err != nil {
			return decimal.Zero, err
		}
		if parent == nil {
			return decimal.Zero, ErrOrderNotFound
		}
		remaining = decimal.Min(remaining, parent.TotalAmount.Sub(parent.RefundedAmount.Decimal))
	}
	return decimal.Max(remaining, decimal.Zero), nil
}

func noPaymentFee(ordercontract.Store, *orderdomain.Order) (money.Amount, error) {
	return money.FromDecimal(decimal.Zero), nil
}
