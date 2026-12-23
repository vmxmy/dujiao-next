package integrationtest

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dujiao-next/internal/app/container"
	"github.com/dujiao-next/internal/constants"
	cardsecretdomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"
	orderapp "github.com/dujiao-next/internal/modules/order/application"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	"github.com/dujiao-next/internal/modules/order/infrastructure/guestguard"
	paymentapp "github.com/dujiao-next/internal/modules/payment/application"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	walletcontract "github.com/dujiao-next/internal/modules/wallet/contract"
	"github.com/dujiao-next/internal/shared/money"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

// 本文件提供买家侧的测试动作：下单、付款、交付、超时与读取凭据。

type inMemoryQueue struct{}

func (inMemoryQueue) Enabled() bool                                  { return true }
func (inMemoryQueue) EnqueueTimeoutCancel(uint, time.Duration) error { return nil }
func (inMemoryQueue) EnqueueStatusEmail(uint, string) error          { return nil }

// useInMemoryOrderQueue 让下单不依赖 Redis；交付与超时由测试直接触发。
func useInMemoryOrderQueue(c *container.Container) {
	c.OrderService = orderapp.NewOrderService(orderapp.OrderServiceOptions{
		OrderStore: c.OrderStore, UserStore: c.UserStore, ProductStore: c.ProductRepo, ProductSKUStore: c.ProductSKURepo,
		CouponStore: c.CouponRepo, CouponUsageStore: c.CouponUsageRepo, PromotionRepo: c.PromotionRepo,
		Queue: inMemoryQueue{}, SettingService: c.SettingService, WalletService: c.WalletService,
		AffiliateService: c.AffiliateService, MemberLevelService: c.MemberLevelService,
		ResellerPricingResolver: c.ResellerPricingResolver, ResellerAccounting: c.ResellerAccountingLedger,
		RiskControlService: c.OrderRiskControlService, ProductMappingService: c.ProductMappingService,
		AccountSKUs: c.SupplyStore, GuestAccessGuard: guestguard.New(), ExpireMinutes: 15,
	})
}

// listed 让供应商提交一个号并由后台通过，返回上架后的供应商视图。
func (f *fixture) listed(t *testing.T, admin string, supplier supplierLogin, name string) map[string]any {
	t.Helper()
	item := f.submitted(t, supplier, name)
	approved := f.call(t, admin, http.MethodPost, itemPath("/admin/supply", item, "/approve"), approval(item))
	require.Equal(t, 0, approved.StatusCode, approved.raw)
	return f.supplierItem(t, supplier, item)
}

func (f *fixture) supplierItem(t *testing.T, supplier supplierLogin, item map[string]any) map[string]any {
	t.Helper()
	return f.call(t, supplier.token, http.MethodGet, itemPath("/supplier", item, ""), nil).ok(t)
}

type buyer struct {
	token    string
	email    string
	password string
}

// member 注册一个有余额的买家。
func (f *fixture) member(t *testing.T, email string) buyer {
	t.Helper()
	token := f.user(t, email)
	var user userdomain.User
	require.NoError(t, f.db.Where("email = ?", email).First(&user).Error)
	_, _, err := f.c.WalletService.Recharge(walletcontract.RechargeInput{
		UserID: user.ID, Amount: money.FromDecimal(decimal.NewFromInt(100000)), Currency: "CNY",
	})
	require.NoError(t, err)
	return buyer{token: token, email: email}
}

func guest(email string) buyer { return buyer{email: email, password: "order-Pa55"} }

func (b buyer) authorization() string {
	if b.token != "" {
		return "Bearer " + b.token
	}
	return "Guest " + base64.RawURLEncoding.EncodeToString([]byte(b.email+"\n"+b.password))
}

func (b buyer) path(path string) string {
	if b.token == "" {
		return "/api/v1/guest" + path
	}
	return "/api/v1" + path
}

func (f *fixture) as(b buyer, method, path string, body any) reply {
	payload, _ := json.Marshal(body)
	request := httptest.NewRequest(method, b.path(path), bytes.NewReader(payload))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", b.authorization())
	return f.do(request)
}

func (f *fixture) order(b buyer, skuID uint, quantity int) reply {
	body := map[string]any{"items": []map[string]any{{"product_id": f.product.ID, "sku_id": skuID, "quantity": quantity}}}
	if b.token == "" {
		body["email"], body["order_password"] = b.email, b.password
	}
	return f.as(b, http.MethodPost, "/orders", body)
}

func (f *fixture) placed(t *testing.T, b buyer, quantity int) *orderdomain.Order {
	t.Helper()
	created := f.order(b, f.sku.ID, quantity).ok(t)
	return f.loadOrder(t, created["order_no"].(string))
}

func (f *fixture) loadOrder(t *testing.T, orderNo string) *orderdomain.Order {
	t.Helper()
	var row orderdomain.Order
	require.NoError(t, f.db.Where("order_no = ?", orderNo).First(&row).Error)
	order, err := f.c.OrderStore.GetByID(row.ID)
	require.NoError(t, err)
	return order
}

// payment 生成一条待支付的在线支付记录，供模拟回调使用。
func (f *fixture) payment(t *testing.T, order *orderdomain.Order) paymentapp.PaymentCallbackInput {
	t.Helper()
	row := paymentdomain.Payment{
		OrderID: order.ID, ChannelID: 1, ProviderType: "official", ChannelType: "test", InteractionMode: "redirect",
		Amount: order.TotalAmount, Currency: order.Currency, Status: constants.PaymentStatusPending,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	require.NoError(t, f.db.Create(&row).Error)
	return paymentapp.PaymentCallbackInput{
		PaymentID: row.ID, OrderNo: order.OrderNo, ChannelID: 1, Status: constants.PaymentStatusSuccess,
		Amount: order.TotalAmount, Currency: order.Currency,
	}
}

func (f *fixture) paid(t *testing.T, order *orderdomain.Order) {
	t.Helper()
	_, err := f.c.PaymentService.HandleCallback(f.payment(t, order))
	require.NoError(t, err)
}

// deliver 执行 worker 的自动交付任务。
func (f *fixture) deliver(t *testing.T, order *orderdomain.Order) {
	t.Helper()
	for _, child := range order.Children {
		_, err := f.c.FulfillmentService.CreateAuto(child.ID)
		require.NoError(t, err)
	}
}

// expire 让订单超时并执行 worker 的取消任务。
func (f *fixture) expire(t *testing.T, order *orderdomain.Order) {
	t.Helper()
	past := time.Now().Add(-time.Minute).UTC()
	require.NoError(t, f.db.Model(&orderdomain.Order{}).Where("id = ?", order.ID).Update("expires_at", past).Error)
	canceled, err := f.c.OrderService.CancelExpiredOrder(order.ID)
	require.NoError(t, err)
	require.Equal(t, constants.OrderStatusCanceled, canceled.Status)
}

func (f *fixture) accounts(b buyer, order *orderdomain.Order) reply {
	return f.as(b, http.MethodGet, "/orders/"+order.OrderNo+"/accounts", nil)
}

func (f *fixture) stock(t *testing.T) int64 {
	t.Helper()
	available, err := f.c.CardSecretRepo.CountAvailable(f.product.ID, f.sku.ID)
	require.NoError(t, err)
	return available
}

func (f *fixture) card(t *testing.T, item map[string]any) cardsecretdomain.Secret {
	t.Helper()
	var card cardsecretdomain.Secret
	require.NoError(t, f.db.Where("secret = ?", fmt.Sprintf("account-item:%.0f", item["id"])).First(&card).Error)
	return card
}

func (f *fixture) orderOf(t *testing.T, childID uint) *orderdomain.Order {
	t.Helper()
	child, err := f.c.OrderStore.GetByID(childID)
	require.NoError(t, err)
	parent, err := f.c.OrderStore.GetByID(*child.ParentID)
	require.NoError(t, err)
	return parent
}
