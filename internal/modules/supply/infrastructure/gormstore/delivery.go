package gormstore

import (
	"fmt"
	"sort"
	"time"

	"github.com/dujiao-next/internal/constants"
	fulfillmentdomain "github.com/dujiao-next/internal/modules/fulfillment/domain"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const backfillBatch = 200

// backfillDeliveries 为引入交付记录之前已交付的成品号补写记录；已补写的订单不会重复处理。
// 当时已全额退款的订单直接记为已退款：买家不再能查看凭据，也不产生应结。
func backfillDeliveries(db *gorm.DB) error {
	for {
		var rows []fulfillmentdomain.Fulfillment
		if err := db.Where("account_refs IS NOT NULL AND account_refs NOT IN ('', 'null', '[]') AND deleted_at IS NULL").
			Where("NOT EXISTS (SELECT 1 FROM account_deliveries d WHERE d.order_id = fulfillments.order_id)").
			Order("id ASC").Limit(backfillBatch).Find(&rows).Error; err != nil {
			return err
		}
		for _, row := range rows {
			if err := backfillDelivery(db, row); err != nil {
				return fmt.Errorf("backfill deliveries of order %d: %w", row.OrderID, err)
			}
		}
		if len(rows) < backfillBatch {
			return nil
		}
	}
}

func backfillDelivery(db *gorm.DB, fulfillment fulfillmentdomain.Fulfillment) error {
	order, err := first[orderdomain.Order](db.Where("id = ?", fulfillment.OrderID))
	if err != nil {
		return err
	}
	var items []supplydomain.Item
	if err := db.Omit("credential_cipher").Where("card_secret_id IN ?", fulfillment.AccountRefs).
		Order("card_secret_id ASC").Find(&items).Error; err != nil {
		return err
	}
	if order == nil || len(items) != len(fulfillment.AccountRefs) {
		return fmt.Errorf("order or delivered items are missing")
	}
	deliveredAt := fulfillment.CreatedAt.UTC()
	if fulfillment.DeliveredAt != nil {
		deliveredAt = fulfillment.DeliveredAt.UTC()
	}
	shares := supplydomain.SplitPaid(order.TotalAmount, len(items))
	deliveries := make([]supplydomain.Delivery, 0, len(items))
	for i, item := range items {
		delivery := supplydomain.Delivery{
			OrderID: order.ID, ItemID: item.ID, CardSecretID: *item.CardSecretID, SupplierID: item.SupplierID,
			PaidAmount: shares[i], Status: supplydomain.DeliveryStatusActive, DeliveredAt: deliveredAt, CreatedAt: deliveredAt,
		}
		if order.Status == constants.OrderStatusRefunded {
			closedAt := order.UpdatedAt.UTC()
			delivery.Status, delivery.RefundKind, delivery.ClosedAt = supplydomain.DeliveryStatusRefunded, supplydomain.RefundKindPrior, &closedAt
		}
		deliveries = append(deliveries, delivery)
	}
	return db.Clauses(clause.OnConflict{DoNothing: true}).Create(&deliveries).Error
}

func (s *Store) CreateDeliveries(rows []supplydomain.Delivery) error {
	return s.db.Create(&rows).Error
}

func (s *Store) DeliveryByID(id uint) (*supplydomain.Delivery, error) {
	return first[supplydomain.Delivery](s.db.Where("id = ?", id))
}

func (s *Store) DeliveriesByIDs(ids []uint) ([]supplydomain.Delivery, error) {
	return findByIDs[supplydomain.Delivery](s.db, ids)
}

func (s *Store) DeliveriesByOrderIDs(orderIDs []uint) ([]supplydomain.Delivery, error) {
	if len(orderIDs) == 0 {
		return nil, nil
	}
	var rows []supplydomain.Delivery
	if err := s.db.Where("order_id IN ?", orderIDs).Find(&rows).Error; err != nil {
		return nil, err
	}
	original := func(row supplydomain.Delivery) uint {
		if row.ReplacesID != nil {
			return *row.ReplacesID
		}
		return row.ID
	}
	sort.Slice(rows, func(i, j int) bool {
		if left, right := original(rows[i]), original(rows[j]); left != right {
			return left < right
		}
		return rows[i].ID < rows[j].ID
	})
	return rows, nil
}

func (s *Store) DeliveriesByItemIDs(itemIDs []uint) ([]supplydomain.Delivery, error) {
	if len(itemIDs) == 0 {
		return nil, nil
	}
	var rows []supplydomain.Delivery
	err := s.db.Where("item_id IN ?", itemIDs).Find(&rows).Error
	return rows, err
}

func (s *Store) LockDelivery(id uint) (*supplydomain.Delivery, error) {
	return first[supplydomain.Delivery](s.db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id))
}

func (s *Store) CloseDelivery(id uint, status, refundKind string, at time.Time) (bool, error) {
	at = at.UTC()
	result := s.db.Model(&supplydomain.Delivery{}).
		Where("id = ? AND status = ?", id, supplydomain.DeliveryStatusActive).
		Updates(map[string]any{"status": status, "refund_kind": refundKind, "closed_at": at, "updated_at": at})
	return result.RowsAffected == 1, result.Error
}

func (s *Store) OpenHold(orderID uint, reason string, at time.Time) (bool, error) {
	at = at.UTC()
	created, err := insertIgnoringConflict(s.db, &supplydomain.DeliveryHold{OrderID: orderID, Reason: reason, CreatedAt: at, UpdatedAt: at})
	if err != nil || created {
		return created, err
	}
	return false, s.db.Model(&supplydomain.DeliveryHold{}).Where("order_id = ? AND resolved_at IS NULL", orderID).
		Updates(map[string]any{"reason": reason, "updated_at": at}).Error
}

func (s *Store) ResolveHold(orderID uint, resolution string, at time.Time) error {
	at = at.UTC()
	return s.db.Model(&supplydomain.DeliveryHold{}).Where("order_id = ? AND resolved_at IS NULL", orderID).
		Updates(map[string]any{"resolution": resolution, "resolved_at": at, "updated_at": at}).Error
}

func (s *Store) RecordHoldRefund(orderID, adminID uint, reason string) error {
	return s.db.Model(&supplydomain.DeliveryHold{}).Where("order_id = ?", orderID).
		Updates(map[string]any{"refunded_by": adminID, "refund_reason": reason}).Error
}

func (s *Store) OpenHoldsByOrderIDs(orderIDs []uint) ([]supplydomain.DeliveryHold, error) {
	if len(orderIDs) == 0 {
		return nil, nil
	}
	var rows []supplydomain.DeliveryHold
	err := s.db.Where("order_id IN ? AND resolved_at IS NULL", orderIDs).Find(&rows).Error
	return rows, err
}

func (s *Store) ListOpenHolds(page, pageSize int) ([]supplydomain.DeliveryHold, int64, error) {
	return findPage[supplydomain.DeliveryHold](s.db.Model(&supplydomain.DeliveryHold{}).Where("resolved_at IS NULL"), page, pageSize)
}

func (s *Store) CreateAfterSale(row *supplydomain.AfterSale) error {
	inserted, err := insertIgnoringConflict(s.db, row)
	if err != nil {
		return err
	}
	if !inserted {
		return supplycontract.ErrAfterSaleOpen
	}
	return nil
}

func (s *Store) AfterSaleByID(id uint) (*supplydomain.AfterSale, error) {
	return first[supplydomain.AfterSale](s.db.Where("id = ?", id))
}

func (s *Store) ListAfterSales(filter supplycontract.AfterSaleFilter) ([]supplydomain.AfterSale, int64, error) {
	query := s.db.Model(&supplydomain.AfterSale{})
	if filter.Status != "" {
		query = query.Where("status = ?", filter.Status)
	}
	if filter.OrderIDs != nil {
		query = query.Where("order_id IN ?", filter.OrderIDs)
	}
	return findPage[supplydomain.AfterSale](query, filter.Page, filter.PageSize)
}

func (s *Store) OpenAfterSalesByDeliveryIDs(deliveryIDs []uint) ([]supplydomain.AfterSale, error) {
	if len(deliveryIDs) == 0 {
		return nil, nil
	}
	var rows []supplydomain.AfterSale
	err := s.db.Where("open_delivery_id IN ?", deliveryIDs).Find(&rows).Error
	return rows, err
}

func (s *Store) ResolveAfterSale(row supplydomain.AfterSale) (bool, error) {
	result := s.db.Model(&supplydomain.AfterSale{}).
		Where("id = ? AND open_delivery_id IS NOT NULL", row.ID).
		Updates(map[string]any{
			"status": row.Status, "open_delivery_id": nil, "resolution": row.Resolution,
			"resolved_by": row.ResolvedBy, "resolved_at": row.ResolvedAt, "replacement_delivery_id": row.ReplacementDeliveryID,
			"no_replace_reason": row.NoReplaceReason, "refund_kind": row.RefundKind, "refund_amount": row.RefundAmount, "refund_record_id": row.RefundRecordID,
		})
	return result.RowsAffected == 1, result.Error
}

func (s *Store) CreateScreenshots(rows []supplydomain.Screenshot) error {
	return s.db.Create(&rows).Error
}

func (s *Store) ScreenshotByID(id uint) (*supplydomain.Screenshot, error) {
	return first[supplydomain.Screenshot](s.db.Where("id = ?", id))
}

func (s *Store) ScreenshotIDs(afterSaleID uint) ([]uint, error) {
	var ids []uint
	err := s.db.Model(&supplydomain.Screenshot{}).Where("after_sale_id = ?", afterSaleID).Order("id ASC").Pluck("id", &ids).Error
	return ids, err
}
