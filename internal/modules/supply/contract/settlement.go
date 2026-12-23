package contract

import (
	"time"

	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
)

// ProofContent 是解密后的付款凭证或售后截图。
type ProofContent struct {
	ContentType string
	Content     []byte
}

// ItemSummary 是售后与结算页面引用一个成品号时显示的内容，只含打码信息。
type ItemSummary struct {
	ItemID        uint              `json:"item_id"`
	SupplierID    uint              `json:"supplier_id"`
	SupplierName  string            `json:"supplier_name"`
	AccountType   map[string]string `json:"account_type"`
	LoginAccount  string            `json:"login_account"`
	ProductID     uint              `json:"-"`
	SKUID         uint              `json:"-"`
	ProductTitle  jsonmap.JSON      `json:"product_title"`
	SKUSpecValues jsonmap.JSON      `json:"sku_spec_values"`
}

// AfterSaleFilter 是后台售后列表的查询条件。
type AfterSaleFilter struct {
	Status   string
	OrderIDs []uint
	Page     int
	PageSize int
}

// PayableFilter 是应结列表的查询条件；供应商端必须带 SupplierID。
type PayableFilter struct {
	SupplierID uint
	Status     string
	Page       int
	PageSize   int
}

// LedgerFilter 是付款与流水列表的查询条件；供应商端必须带 SupplierID。
type LedgerFilter struct {
	SupplierID uint
	Page       int
	PageSize   int
}

// DeliveryStore 持久化交付记录；查不到时返回 nil, nil。
type DeliveryStore interface {
	CreateDeliveries(rows []supplydomain.Delivery) error
	DeliveryByID(id uint) (*supplydomain.Delivery, error)
	DeliveriesByIDs(ids []uint) ([]supplydomain.Delivery, error)
	// DeliveriesByOrderIDs 按原始号的交付顺序返回，换上的新号紧跟在被换掉的号后面。
	DeliveriesByOrderIDs(orderIDs []uint) ([]supplydomain.Delivery, error)
	DeliveriesByItemIDs(itemIDs []uint) ([]supplydomain.Delivery, error)
	// LockDelivery 在事务内占住交付记录，使同一个号的售后处理互斥。
	LockDelivery(id uint) (*supplydomain.Delivery, error)
	// CloseDelivery 把仍有效的交付置为已更换或已退款；已经关闭时返回 false。
	CloseDelivery(id uint, status, refundKind string, at time.Time) (bool, error)
	HoldStore
}

// HoldStore 持久化被扣住的交付；写入时调用方必须已锁定订单。
type HoldStore interface {
	// OpenHold 登记一个待处理交付；已有未处理的登记时只更新原因并返回 false。
	OpenHold(orderID uint, reason string, at time.Time) (bool, error)
	// ResolveHold 在订单交付或全额退款后结束登记；没有登记时不做任何事。
	ResolveHold(orderID uint, resolution string, at time.Time) error
	// RecordHoldRefund 记录是谁因为什么原因从待处理列表全额退款。
	RecordHoldRefund(orderID, adminID uint, reason string) error
	// OpenHoldsByOrderIDs 返回这些订单中仍待处理的登记。
	OpenHoldsByOrderIDs(orderIDs []uint) ([]supplydomain.DeliveryHold, error)
	ListOpenHolds(page, pageSize int) ([]supplydomain.DeliveryHold, int64, error)
}

// AfterSaleStore 持久化售后登记与截图。
type AfterSaleStore interface {
	// CreateAfterSale 在该号已有处理中的售后时返回 ErrAfterSaleOpen。
	CreateAfterSale(row *supplydomain.AfterSale) error
	AfterSaleByID(id uint) (*supplydomain.AfterSale, error)
	ListAfterSales(filter AfterSaleFilter) ([]supplydomain.AfterSale, int64, error)
	// OpenAfterSalesByDeliveryIDs 返回这些交付中处理中的售后。
	OpenAfterSalesByDeliveryIDs(deliveryIDs []uint) ([]supplydomain.AfterSale, error)
	// ResolveAfterSale 写入处理结果；售后已经处理完时返回 false。
	ResolveAfterSale(row supplydomain.AfterSale) (bool, error)
	CreateScreenshots(rows []supplydomain.Screenshot) error
	ScreenshotByID(id uint) (*supplydomain.Screenshot, error)
	ScreenshotIDs(afterSaleID uint) ([]uint, error)
}

// SettlementStore 持久化违规、应结、流水与付款；除列表与余额外，写入前必须先占住供应商行。
type SettlementStore interface {
	// CreateViolation 在该号已有有效违规时返回 false。
	CreateViolation(row *supplydomain.Violation) (bool, error)
	// RevokeViolation 撤销该号的有效违规；没有有效违规时返回 false。
	RevokeViolation(itemID, adminID uint, reason string, at time.Time) (bool, error)
	// ViolationsByItemIDs 只返回仍然有效的违规。
	ViolationsByItemIDs(itemIDs []uint) ([]supplydomain.Violation, error)
	// ViolationHistory 返回一个号的全部违规记录，含已撤销的。
	ViolationHistory(itemID uint) ([]supplydomain.Violation, error)
	// BannedIdentities 返回 hashes 中属于有效违规号的登录账号或主邮箱。
	BannedIdentities(hashes []string) ([]string, error)
	ItemsByIDs(ids []uint) ([]supplydomain.Item, error)
	ItemsInScope(scope DelistScope) ([]supplydomain.Item, error)

	// SuppliersWithAccruals 返回有应结待生成的供应商。
	SuppliersWithAccruals(deliveredBefore time.Time) ([]uint, error)
	// AccruableDeliveries 返回该供应商可以生成应结的交付。
	AccruableDeliveries(supplierID uint, deliveredBefore time.Time, limit int) ([]supplydomain.Delivery, error)
	CreatePayable(row *supplydomain.Payable) error
	PayableByDeliveryID(deliveryID uint) (*supplydomain.Payable, error)
	PayablesByIDs(ids []uint) ([]supplydomain.Payable, error)
	ListPayables(filter PayableFilter) ([]supplydomain.Payable, int64, error)
	// PaidPayableIDs 返回 ids 中处于未冲正付款里的应结。
	PaidPayableIDs(ids []uint) ([]uint, error)

	AppendEntries(rows []supplydomain.LedgerEntry) error
	// EntriesByPayableIDs 按写入顺序返回这些应结自己的流水。
	EntriesByPayableIDs(ids []uint) ([]supplydomain.LedgerEntry, error)
	// Balances 由流水汇总余额；没有流水的供应商不返回。
	Balances(supplierIDs []uint) ([]supplydomain.Balance, error)

	CreatePayment(row *supplydomain.Payment) error
	CreatePaymentItems(rows []supplydomain.PaymentItem) error
	PaymentByID(id uint) (*supplydomain.Payment, error)
	ReversalOf(paymentID uint) (*supplydomain.Payment, error)
	// ReversedPaymentIDs 返回 ids 中已被冲正的付款。
	ReversedPaymentIDs(ids []uint) ([]uint, error)
	ListPayments(filter LedgerFilter) ([]supplydomain.Payment, int64, error)
	PaymentItemsByPaymentIDs(ids []uint) ([]supplydomain.PaymentItem, error)
}
