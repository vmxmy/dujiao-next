package refund

import (
	"fmt"
	"strings"
	"time"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"

	orderapp "github.com/dujiao-next/internal/modules/order/application"
	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	settingsapp "github.com/dujiao-next/internal/modules/settings/application"
	settingscontract "github.com/dujiao-next/internal/modules/settings/contract"
	walletcontract "github.com/dujiao-next/internal/modules/wallet/contract"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
)

// AdminRefundToWalletInput describes an order refund whose settlement target
// is the registered user's wallet.
type AdminRefundToWalletInput struct {
	OrderID uint
	Amount  money.Amount
	Remark  string
}

// AdminRefundToWallet executes the order refund workflow and delegates only
// the account credit to Wallet. Order state, refund records, affiliate
// reversals, and reseller accounting remain owned by the order context.
func (s *Service) AdminRefundToWallet(
	input AdminRefundToWalletInput,
) (*orderdomain.Order, *walletdomain.Transaction, *orderdomain.OrderRefundRecord, error) {
	if input.OrderID == 0 {
		return nil, nil, nil, ErrOrderNotFound
	}
	amount := input.Amount.Decimal.Round(2)
	if amount.LessThanOrEqual(decimal.Zero) {
		return nil, nil, nil, walletcontract.ErrInvalidAmount
	}
	if s == nil || s.wallets == nil {
		return nil, nil, nil, walletcontract.ErrAccountNotFound
	}

	var (
		transactionResult  *walletdomain.Transaction
		refundRecordResult *orderdomain.OrderRefundRecord
	)

	config, err := s.refundConfig()
	if err != nil {
		return nil, nil, nil, err
	}

	err = s.orderStore.WithinTransaction(func(tx ordercontract.Transaction) error {
		locked, err := tx.Orders().GetByIDForUpdate(input.OrderID)
		if err != nil {
			return err
		}
		if locked == nil {
			return ErrOrderNotFound
		}
		if err := orderapp.EnsureNoDeliveredAccounts(tx, locked.ID); err != nil {
			return err
		}
		transactionResult, refundRecordResult, err = s.refundToWalletInTx(tx, *locked, amount, input.Remark, config)
		return err
	})
	if err != nil {
		return nil, nil, nil, err
	}

	order, err := s.orderStore.GetByID(input.OrderID)
	if err != nil {
		return nil, nil, nil, ErrOrderFetchFailed
	}
	if order == nil {
		return nil, nil, nil, ErrOrderNotFound
	}
	return order, transactionResult, refundRecordResult, nil
}

// refundToWalletInTx 在调用方事务内把 amount 退到买家余额；order 必须已在该事务内锁定。
func (s *Service) refundToWalletInTx(
	tx ordercontract.Transaction, order orderdomain.Order, amount decimal.Decimal, rawRemark string, config settingscontract.OrderRefundConfig,
) (*walletdomain.Transaction, *orderdomain.OrderRefundRecord, error) {
	remark := strings.TrimSpace(rawRemark)
	walletRemark := remark
	if walletRemark == "" {
		walletRemark = "管理员退款到余额"
	}
	reference := fmt.Sprintf("order:%d:admin_refund:%d", order.ID, time.Now().UnixNano())
	orderRepository := tx.Orders()
	if order.UserID == 0 {
		return nil, nil, walletcontract.ErrNotSupportedForGuest
	}
	if order.PaidAt == nil {
		return nil, nil, ErrOrderStatusInvalid
	}
	now := time.Now()
	if settingsapp.IsOrderRefundWindowExpired(order.CreatedAt, order.PaidAt, config.MaxRefundDays, now) {
		return nil, nil, ErrOrderRefundExpired
	}
	if order.TotalAmount.Decimal.LessThanOrEqual(decimal.Zero) {
		return nil, nil, ErrOrderStatusInvalid
	}
	refundedBefore := order.RefundedAmount.Decimal.Round(2)
	refundable := order.TotalAmount.Decimal.Sub(refundedBefore).Round(2)
	if amount.GreaterThan(refundable) {
		return nil, nil, walletcontract.ErrRefundExceeded
	}
	if err := reserveParentRefund(orderRepository, &order, amount, now); err != nil {
		return nil, nil, err
	}

	_, transaction, err := s.wallets.CreditInTransaction(
		tx.Wallets(),
		walletcontract.CreditInput{
			UserID:    order.UserID,
			Amount:    money.FromDecimal(amount),
			Currency:  order.Currency,
			Type:      constants.WalletTxnTypeAdminRefund,
			Reference: reference,
			Remark:    walletRemark,
			OrderID:   &order.ID,
		},
	)
	if err != nil {
		return nil, nil, err
	}

	newRefunded := refundedBefore.Add(amount).Round(2)
	updates := map[string]interface{}{
		"refunded_amount": money.FromDecimal(newRefunded),
		"updated_at":      now,
	}
	markRefunded := newRefunded.GreaterThanOrEqual(order.TotalAmount.Decimal.Round(2))
	if markRefunded {
		updates["status"] = constants.OrderStatusRefunded
	} else {
		updates["status"] = constants.OrderStatusPartiallyRefunded
	}
	if err := orderRepository.UpdateFields(order.ID, updates); err != nil {
		return nil, nil, ErrOrderUpdateFailed
	}
	if order.ParentID == nil {
		targetStatus := constants.OrderStatusPartiallyRefunded
		if markRefunded {
			targetStatus = constants.OrderStatusRefunded
		}
		if err := applyParentRefundChildStatusUpdates(orderRepository, order.ID, targetStatus, now); err != nil {
			return nil, nil, ErrOrderUpdateFailed
		}
	} else if _, err := orderapp.SyncParentStatus(orderRepository, *order.ParentID, now); err != nil {
		return nil, nil, ErrOrderUpdateFailed
	}
	if markRefunded {
		if err := orderapp.ReleaseRefundedAccounts(tx, order.ID, now); err != nil {
			return nil, nil, err
		}
	}
	if s.affiliateRefund != nil {
		if err := s.affiliateRefund.HandleOrderRefunded(
			tx.Affiliates(),
			&order,
			amount,
			refundedBefore,
			"order_refunded_to_wallet",
		); err != nil {
			return nil, nil, err
		}
	}

	currency := strings.ToUpper(strings.TrimSpace(order.Currency))
	if currency == "" {
		currency = "CNY"
	}
	record := &orderdomain.OrderRefundRecord{
		UserID:                   order.UserID,
		GuestEmail:               order.GuestEmail,
		OrderID:                  order.ID,
		Type:                     constants.OrderRefundTypeWallet,
		Amount:                   money.FromDecimal(amount),
		PaymentFeeRefunded:       false,
		PaymentFeeRefundedAmount: money.FromDecimal(decimal.Zero),
		Currency:                 currency,
		Remark:                   remark,
		CreatedAt:                now,
		UpdatedAt:                now,
	}
	if err := orderRepository.CreateRefundRecord(record); err != nil {
		return nil, nil, ErrRefundRecordCreateFailed
	}
	if s.resellerAccounting != nil {
		if err := s.resellerAccounting.HandleRefundDeduct(tx.ResellerAccounting(), &order, record, refundedBefore); err != nil {
			return nil, nil, err
		}
	}
	if err := orderRepository.ApplyOrderRefund(order.UserID, amount); err != nil {
		return nil, nil, err
	}
	return transaction, record, nil
}
