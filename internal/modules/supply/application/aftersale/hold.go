package aftersale

import (
	"fmt"
	"time"

	"github.com/dujiao-next/internal/logger"
	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"
)

// HoldView 是一个已付款但交付被扣住的（子）订单。
type HoldView struct {
	OrderID          uint         `json:"order_id"`
	OrderNo          string       `json:"order_no"`
	ParentOrderID    *uint        `json:"parent_order_id"`
	IsGuest          bool         `json:"is_guest"`
	Currency         string       `json:"currency"`
	Reason           string       `json:"reason"`
	CreatedAt        time.Time    `json:"created_at"`
	ProductTitle     jsonmap.JSON `json:"product_title"`
	Quantity         int          `json:"quantity"`
	AvailableStock   int64        `json:"available_stock"`
	RefundableAmount money.Amount `json:"refundable_amount"`
}

// ListHolds 返回等待后台处理的交付。
func (s *Service) ListHolds(page, pageSize int) ([]HoldView, int64, error) {
	rows, total, err := s.store.ListOpenHolds(page, pageSize)
	if err != nil {
		return nil, 0, err
	}
	views := make([]HoldView, 0, len(rows))
	for _, row := range rows {
		order, err := s.orders.GetByID(row.OrderID)
		if err != nil {
			return nil, 0, err
		}
		if order == nil {
			return nil, 0, fmt.Errorf("held order %d is missing", row.OrderID)
		}
		view := HoldView{
			OrderID: row.OrderID, OrderNo: order.OrderNo, ParentOrderID: order.ParentID, IsGuest: order.UserID == 0,
			Currency: order.Currency, Reason: row.Reason, CreatedAt: row.CreatedAt,
		}
		for _, item := range order.Items {
			view.ProductTitle = item.TitleJSON
			view.Quantity += item.Quantity
			if view.AvailableStock, err = s.stock.CountAvailable(item.ProductID, item.SKUID); err != nil {
				return nil, 0, err
			}
		}
		if view.RefundableAmount, err = s.refunds.Refundable(row.OrderID); err != nil {
			return nil, 0, err
		}
		views = append(views, view)
	}
	return views, total, nil
}

// RefundHeld 全额退回一个待处理的交付：占用的违规号撤下，没有问题的号放回可售。
func (s *Service) RefundHeld(orderID, adminID uint, rawReason string) error {
	reason, err := requireText(rawReason)
	if err != nil {
		return err
	}
	recordID, err := s.refunds.RefundUndelivered(orderID, "成品号无法交付，全额退款", func(tx ordercontract.Transaction) error {
		open, err := tx.AccountItems().OpenHoldsByOrderIDs([]uint{orderID})
		if err != nil {
			return err
		}
		if len(open) == 0 {
			return supplycontract.ErrHoldNotFound
		}
		return tx.AccountItems().RecordHoldRefund(orderID, adminID, reason)
	})
	if err != nil {
		return err
	}
	if recordID != nil {
		if err := s.notifier.NotifyRefunded(orderID, *recordID); err != nil {
			logger.Warnw("held_order_refund_notify_failed", "order_id", orderID, "error", err)
		}
	}
	return nil
}
