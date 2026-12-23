package aftersale

import (
	"strings"
	"time"

	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
	"github.com/dujiao-next/internal/shared/money"

	"github.com/shopspring/decimal"
)

const orderSearchLimit = 50

// Query 是后台售后列表的查询条件。
type Query struct {
	Status   string
	OrderNo  string
	Page     int
	PageSize int
}

// View 是一条售后登记。只含打码后的账号，不含凭据。
type View struct {
	ID             uint                       `json:"id"`
	DeliveryID     uint                       `json:"delivery_id"`
	OrderID        uint                       `json:"order_id"`
	OrderNo        string                     `json:"order_no"`
	ParentOrderID  *uint                      `json:"parent_order_id"`
	IsGuest        bool                       `json:"is_guest"`
	Currency       string                     `json:"currency"`
	Item           supplycontract.ItemSummary `json:"item"`
	FirstContactAt time.Time                  `json:"first_contact_at"`
	DeliveredAt    time.Time                  `json:"delivered_at"`
	InWarranty     bool                       `json:"in_warranty"`
	Reason         string                     `json:"reason"`
	Status         string                     `json:"status"`
	CreatedBy      uint                       `json:"created_by"`
	CreatedAt      time.Time                  `json:"created_at"`
	Resolution     string                     `json:"resolution"`
	ResolvedBy     *uint                      `json:"resolved_by"`
	ResolvedAt     *time.Time                 `json:"resolved_at"`
	// NoReplaceReason 是有库存却直接退款的原因，只给后台看。
	NoReplaceReason string        `json:"no_replace_reason"`
	RefundKind      string        `json:"refund_kind"`
	RefundAmount    *money.Amount `json:"refund_amount"`
}

// Detail 附带处理时需要的信息：能否换号、剩余库存、可退金额与截图编号。
type Detail struct {
	View
	// IsReplacement 表示这已经是换上的号，不能再换。
	IsReplacement    bool                        `json:"is_replacement"`
	ReplacementStock int64                       `json:"replacement_stock"`
	RefundableAmount money.Amount                `json:"refundable_amount"`
	ScreenshotIDs    []uint                      `json:"screenshot_ids"`
	Replacement      *supplycontract.ItemSummary `json:"replacement"`
}

// List 返回售后登记，可按状态与订单号筛选。
func (s *Service) List(query Query) ([]View, int64, error) {
	filter := supplycontract.AfterSaleFilter{Status: query.Status, Page: query.Page, PageSize: query.PageSize}
	// 子订单号是「父订单号-序号」，按父订单查找。
	if parentNo, _, _ := strings.Cut(strings.TrimSpace(query.OrderNo), "-"); parentNo != "" {
		orders, _, err := s.orders.ListAdmin(ordercontract.ListFilter{OrderNo: parentNo, Page: 1, PageSize: orderSearchLimit})
		if err != nil {
			return nil, 0, err
		}
		filter.OrderIDs = []uint{}
		for _, order := range orders {
			filter.OrderIDs = append(filter.OrderIDs, order.ID)
			for _, child := range order.Children {
				filter.OrderIDs = append(filter.OrderIDs, child.ID)
			}
		}
		if len(filter.OrderIDs) == 0 {
			return []View{}, 0, nil
		}
	}
	rows, total, err := s.store.ListAfterSales(filter)
	if err != nil {
		return nil, 0, err
	}
	views, err := s.views(rows)
	return views, total, err
}

// Get 返回一条售后登记的详情。
func (s *Service) Get(id uint) (*Detail, error) {
	afterSale, err := s.afterSaleByID(id)
	if err != nil {
		return nil, err
	}
	views, err := s.views([]supplydomain.AfterSale{*afterSale})
	if err != nil {
		return nil, err
	}
	delivery, err := s.deliveryByID(afterSale.DeliveryID)
	if err != nil {
		return nil, err
	}
	screenshots, err := s.store.ScreenshotIDs(id)
	if err != nil {
		return nil, err
	}
	detail := &Detail{
		View: views[0], IsReplacement: delivery.ReplacesID != nil, ScreenshotIDs: screenshots,
		RefundableAmount: money.FromDecimal(decimal.Zero),
	}
	if afterSale.ReplacementDeliveryID != nil {
		replacement, err := s.deliveryByID(*afterSale.ReplacementDeliveryID)
		if err != nil {
			return nil, err
		}
		summaries, err := s.accounts.ItemSummaries([]uint{replacement.ItemID})
		if err != nil {
			return nil, err
		}
		summary := summaries[replacement.ItemID]
		detail.Replacement = &summary
	}
	if afterSale.OpenDeliveryID == nil {
		return detail, nil
	}
	if detail.ReplacementStock, err = s.stock.CountAvailable(detail.Item.ProductID, detail.Item.SKUID); err != nil {
		return nil, err
	}
	remaining, err := s.refunds.Refundable(delivery.OrderID)
	if err != nil {
		return nil, err
	}
	detail.RefundableAmount = money.FromDecimal(decimal.Min(delivery.PaidAmount.Decimal, remaining.Decimal))
	return detail, nil
}

// Screenshot 返回某条售后的一张截图；编号不属于该售后时按不存在处理。
func (s *Service) Screenshot(afterSaleID, id uint) (*supplycontract.ProofContent, error) {
	screenshot, err := s.store.ScreenshotByID(id)
	if err != nil {
		return nil, err
	}
	if screenshot == nil || screenshot.AfterSaleID != afterSaleID {
		return nil, supplycontract.ErrScreenshotNotFound
	}
	return s.accounts.OpenProof(screenshot.ContentType, screenshot.ContentCipher)
}

func (s *Service) views(rows []supplydomain.AfterSale) ([]View, error) {
	orderIDs := make([]uint, 0, len(rows))
	itemIDs := make([]uint, 0, len(rows))
	deliveryIDs := make([]uint, 0, len(rows))
	for _, row := range rows {
		orderIDs = append(orderIDs, row.OrderID)
		itemIDs = append(itemIDs, row.ItemID)
		deliveryIDs = append(deliveryIDs, row.DeliveryID)
	}
	orders, err := s.orders.GetByIDs(orderIDs)
	if err != nil {
		return nil, err
	}
	orderByID := make(map[uint]orderdomain.Order, len(orders))
	for _, order := range orders {
		orderByID[order.ID] = order
	}
	summaries, err := s.accounts.ItemSummaries(itemIDs)
	if err != nil {
		return nil, err
	}
	deliveries, err := s.store.DeliveriesByIDs(deliveryIDs)
	if err != nil {
		return nil, err
	}
	deliveredAt := make(map[uint]time.Time, len(deliveries))
	for _, delivery := range deliveries {
		deliveredAt[delivery.ID] = delivery.DeliveredAt
	}
	views := make([]View, 0, len(rows))
	for _, row := range rows {
		order := orderByID[row.OrderID]
		views = append(views, View{
			ID: row.ID, DeliveryID: row.DeliveryID, OrderID: row.OrderID, OrderNo: order.OrderNo, ParentOrderID: order.ParentID,
			IsGuest: order.UserID == 0, Currency: order.Currency, Item: summaries[row.ItemID],
			FirstContactAt: row.FirstContactAt, DeliveredAt: deliveredAt[row.DeliveryID], InWarranty: row.InWarranty,
			Reason: row.Reason, Status: row.Status, CreatedBy: row.CreatedBy, CreatedAt: row.CreatedAt,
			Resolution: row.Resolution, ResolvedBy: row.ResolvedBy, ResolvedAt: row.ResolvedAt,
			NoReplaceReason: row.NoReplaceReason, RefundKind: row.RefundKind, RefundAmount: row.RefundAmount,
		})
	}
	return views, nil
}
