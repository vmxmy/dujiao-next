package container

import (
	"github.com/dujiao-next/internal/constants"
	orderapp "github.com/dujiao-next/internal/modules/order/application"
	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	orderqueue "github.com/dujiao-next/internal/modules/order/infrastructure/queueadapter"
	"github.com/dujiao-next/internal/modules/supply/application/aftersale"
	"github.com/dujiao-next/internal/modules/supply/application/settlement"
	"github.com/dujiao-next/internal/queue"
)

// initAccountAfterSaleServices 装配成品号售后与供应商结算，依赖供货、订单与退款服务。
func (c *Container) initAccountAfterSaleServices() {
	c.SupplySettlementService = settlement.NewService(c.SupplyStore, c.SupplyService, nil)
	c.AccountAfterSaleService = aftersale.NewService(aftersale.Dependencies{
		Store: c.SupplyStore, Orders: c.OrderStore, Refunds: c.OrderRefundService, Accounts: c.SupplyService,
		Stock: c.CardSecretRepo, Notifier: accountAfterSaleNotifier{container: c},
	})
}

// accountAfterSaleNotifier 用订单状态邮件通知买家，队列任务只含订单编号与类型。
type accountAfterSaleNotifier struct {
	container *Container
}

func (n accountAfterSaleNotifier) NotifyReplaced(orderID uint) error {
	c := n.container
	order, err := n.rootOrder(orderID)
	if err != nil || order == nil {
		return err
	}
	var orderQueue ordercontract.Queue = orderqueue.New(c.QueueClient)
	_, err = orderapp.EnqueueStatusEmailTaskIfEligible(
		c.OrderStore, orderQueue, c.SettingService, c.Config.Email, order.ID, constants.OrderEmailAccountReplaced)
	return err
}

func (n accountAfterSaleNotifier) NotifyRefunded(orderID, refundRecordID uint) error {
	order, err := n.rootOrder(orderID)
	if err != nil || order == nil || n.container.QueueClient == nil {
		return err
	}
	return n.container.QueueClient.EnqueueOrderStatusEmail(queue.OrderStatusEmailPayload{
		OrderID: order.ID, Status: order.Status, RefundRecordID: refundRecordID,
	})
}

func (n accountAfterSaleNotifier) rootOrder(orderID uint) (*orderdomain.Order, error) {
	order, err := n.container.OrderStore.GetByID(orderID)
	if err != nil || order == nil || order.ParentID == nil {
		return order, err
	}
	return n.container.OrderStore.GetByID(*order.ParentID)
}
