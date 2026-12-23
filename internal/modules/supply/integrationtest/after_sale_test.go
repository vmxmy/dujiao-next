package integrationtest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dujiao-next/internal/constants"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
	"github.com/dujiao-next/internal/shared/money"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

const screenshotMarker = "SCREENSHOT-PLAINTEXT-MARKER"

// bought 下单、付款并交付 quantity 个号，返回订单与按交付顺序排列的交付记录。
func (f *fixture) bought(t *testing.T, b buyer, quantity int) (*orderdomain.Order, []supplydomain.Delivery) {
	t.Helper()
	order := f.placed(t, b, quantity)
	f.paid(t, order)
	f.deliver(t, order)
	return order, f.deliveries(t, order)
}

func (f *fixture) deliveries(t *testing.T, order *orderdomain.Order) []supplydomain.Delivery {
	t.Helper()
	rows, err := f.c.SupplyStore.DeliveriesByOrderIDs([]uint{order.Children[0].ID})
	require.NoError(t, err)
	return rows
}

// age 把交付时间提前，模拟时间流逝。
func (f *fixture) age(t *testing.T, delivery supplydomain.Delivery, by time.Duration) supplydomain.Delivery {
	t.Helper()
	delivery.DeliveredAt = delivery.DeliveredAt.Add(-by).UTC()
	require.NoError(t, f.db.Model(&supplydomain.Delivery{}).Where("id = ?", delivery.ID).Update("delivered_at", delivery.DeliveredAt).Error)
	return delivery
}

func (f *fixture) register(t *testing.T, token string, deliveryID uint, contactAt time.Time) reply {
	t.Helper()
	var buffer bytes.Buffer
	writer := multipart.NewWriter(&buffer)
	for key, value := range map[string]string{
		"delivery_id": fmt.Sprint(deliveryID), "first_contact_at": contactAt.Format(time.RFC3339Nano), "reason": "首次登录失败，买家邮箱 buyer@example.com",
	} {
		require.NoError(t, writer.WriteField(key, value))
	}
	part, err := writer.CreateFormFile("file", "shot.png")
	require.NoError(t, err)
	_, err = part.Write([]byte("\x89PNG\r\n\x1a\n" + screenshotMarker))
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	return f.send(token, http.MethodPost, "/admin/account-after-sales", writer.FormDataContentType(), buffer.Bytes())
}

// opened 登记一次在交付时刻联系的质保内售后。
func (f *fixture) opened(t *testing.T, token string, delivery supplydomain.Delivery) uint {
	t.Helper()
	return uint(f.register(t, token, delivery.ID, delivery.DeliveredAt).ok(t)["id"].(float64))
}

func (f *fixture) resolve(t *testing.T, token string, id uint, action string, body map[string]any) reply {
	t.Helper()
	if body == nil {
		body = map[string]any{}
	}
	body["reason"] = "核实后处理"
	return f.call(t, token, http.MethodPost, fmt.Sprintf("/admin/account-after-sales/%d/%s", id, action), body)
}

func deliveredAccounts(t *testing.T, r reply) []map[string]any {
	t.Helper()
	var result []map[string]any
	for _, group := range r.list(t) {
		for _, account := range group["accounts"].([]any) {
			result = append(result, account.(map[string]any))
		}
	}
	return result
}

func (f *fixture) loginOf(t *testing.T, itemID uint) string {
	t.Helper()
	values, err := f.c.SupplyService.RevealCredentials(revealFor(itemID))
	require.NoError(t, err)
	return values["login_account"]
}

func concurrently(count int, run func(i int) reply) []reply {
	replies := make([]reply, count)
	var group sync.WaitGroup
	for i := range count {
		group.Go(func() { replies[i] = run(i) })
	}
	group.Wait()
	return replies
}

func succeeded(replies []reply) int {
	total := 0
	for _, r := range replies {
		if r.StatusCode == 0 && r.http.Code == http.StatusOK {
			total++
		}
	}
	return total
}

func TestReplacementHappensOnceAndHidesTheOldAccount(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin, support := f.superAdmin(t, "admin"), f.admin(t, "support", false, "support")
		supplier := f.supplier(t, admin, "alpha")
		for _, name := range []string{"acct1", "acct2", "acct3", "acct4"} {
			f.listed(t, admin, supplier, name)
		}
		visitor := guest("guest@example.com")
		order, bought := f.bought(t, visitor, 2)
		oldLogin, keptLogin := f.loginOf(t, bought[0].ItemID), f.loginOf(t, bought[1].ItemID)
		id := f.opened(t, support, bought[0])
		require.Contains(t, f.register(t, support, bought[0].ID, bought[0].DeliveredAt).Msg, "处理中的售后")

		replies := concurrently(6, func(int) reply { return f.resolve(t, support, id, "replace", nil) })
		require.Equal(t, 1, succeeded(replies))
		require.EqualValues(t, 1, f.stock(t), "只取走一个库存")

		rows := f.deliveries(t, order)
		require.Len(t, rows, 3)
		require.Equal(t, supplydomain.DeliveryStatusReplaced, rows[0].Status)
		require.Equal(t, bought[0].ID, *rows[1].ReplacesID)
		require.Equal(t, rows[0].PaidAmount.String(), rows[1].PaidAmount.String())

		got := f.accounts(visitor, order)
		require.NotContains(t, got.raw, oldLogin, "换掉的号不能再取得凭据")
		require.Contains(t, got.raw, keptLogin)
		require.Contains(t, got.raw, f.loginOf(t, rows[1].ItemID))
		accounts := deliveredAccounts(t, got)
		require.Equal(t, "replaced", accounts[0]["status"])
		require.Empty(t, accounts[0]["fields"])

		second := f.opened(t, support, rows[1])
		refused := f.resolve(t, support, second, "replace", nil)
		require.Equal(t, 400, refused.StatusCode)
		require.Contains(t, refused.Msg, "只能退款")

		// 旧号永久停售：不能重新上架，同一邮箱也不能再次录入。
		require.Equal(t, 400, f.call(t, admin, http.MethodPost, fmt.Sprintf("/admin/supply/items/%d/delist", rows[0].ItemID), map[string]any{"reason": "x"}).StatusCode)
		name := strings.TrimSuffix(oldLogin, "-login@example.com")
		_, rowErrors := f.call(t, supplier.token, http.MethodPost, "/supplier/batches",
			f.submitBody(f.proof(t, supplier.token, "/supplier"), credentials(name))).submitted(t)
		require.NotEmpty(t, rowErrors)
	})
}

func TestReplacementNeedsStockAndWarranty(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		supplier := f.supplier(t, admin, "alpha")
		f.listed(t, admin, supplier, "acct1")
		_, bought := f.bought(t, guest("guest@example.com"), 1)
		delivery := f.age(t, bought[0], 30*time.Hour)
		limit := delivery.DeliveredAt.Add(supplydomain.WarrantyPeriod)

		for _, invalid := range []time.Time{delivery.DeliveredAt.Add(-time.Second), time.Now().Add(time.Minute)} {
			require.Contains(t, f.register(t, admin, delivery.ID, invalid).Msg, "首次联系时间")
		}
		late := uint(f.register(t, admin, delivery.ID, limit.Add(time.Millisecond)).ok(t)["id"].(float64))
		require.Contains(t, f.resolve(t, admin, late, "replace", nil).Msg, "超出质保期")
		require.Equal(t, 400, f.resolve(t, admin, late, "refund", map[string]any{"kind": "warranty"}).StatusCode)
		require.Equal(t, 0, f.resolve(t, admin, late, "reject", nil).StatusCode)

		onTime := uint(f.register(t, admin, delivery.ID, limit).ok(t)["id"].(float64))
		detail := f.call(t, admin, http.MethodGet, fmt.Sprintf("/admin/account-after-sales/%d", onTime), nil).ok(t)
		require.Equal(t, true, detail["in_warranty"], "正好满 24 小时仍算质保内")
		require.Contains(t, f.resolve(t, admin, onTime, "replace", nil).Msg, "没有可售库存")
		require.Equal(t, 400, f.resolve(t, admin, onTime, "refund", map[string]any{"kind": "goodwill"}).StatusCode)
		require.Equal(t, 0, f.resolve(t, admin, onTime, "refund", map[string]any{"kind": "warranty"}).StatusCode)
	})
}

func TestRefundsReturnEachAccountsShare(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		supplier := f.supplier(t, admin, "alpha")
		for i := range 6 {
			f.listed(t, admin, supplier, fmt.Sprintf("acct%d", i))
		}
		for _, b := range []buyer{f.member(t, "buyer@example.com"), guest("guest@example.com")} {
			order := f.placed(t, b, 3)
			// 优惠后的实付除不尽 3：每个号按分摊到分的金额退。
			paid := money.FromDecimal(decimal.RequireFromString("100.00"))
			require.NoError(t, f.db.Model(&orderdomain.Order{}).Where("id IN ?", []uint{order.ID, order.Children[0].ID}).
				Updates(map[string]any{"total_amount": paid, "online_paid_amount": paid}).Error)
			order = f.loadOrder(t, order.OrderNo)
			f.paid(t, order)
			f.deliver(t, order)

			total := decimal.Zero
			for i, delivery := range f.deliveries(t, order) {
				id := f.opened(t, admin, delivery)
				replies := concurrently(3, func(int) reply {
					return f.resolve(t, admin, id, "refund", map[string]any{"kind": "warranty", "no_replace_reason": "买家坚持退款"})
				})
				require.Equal(t, 1, succeeded(replies))
				current := f.loadOrder(t, order.OrderNo)
				total = total.Add(delivery.PaidAmount.Decimal)
				require.True(t, current.RefundedAmount.Equal(total), "父订单已退 %s", current.RefundedAmount)
				require.True(t, current.Children[0].RefundedAmount.Equal(total))
				got := deliveredAccounts(t, f.accounts(b, order))
				require.Equal(t, "refunded", got[i]["status"])
				require.Empty(t, got[i]["fields"])
				if i < 2 {
					require.Equal(t, constants.OrderStatusPartiallyRefunded, current.Children[0].Status)
					require.NotEmpty(t, got[2]["fields"], "不影响同单的其他号")
				} else {
					require.Equal(t, constants.OrderStatusRefunded, current.Children[0].Status)
				}
			}
			require.Equal(t, "100", total.String(), "合计等于实付")
			records, err := f.c.OrderStore.ListRefundRecordsByOrderIDs([]uint{order.Children[0].ID})
			require.NoError(t, err)
			require.Len(t, records, 3)
			kind := constants.OrderRefundTypeManual
			if b.token != "" {
				kind = constants.OrderRefundTypeWallet
			}
			require.Equal(t, kind, records[0].Type)
		}
		var credited []walletdomain.Transaction
		require.NoError(t, f.db.Where("type = ?", constants.WalletTxnTypeAdminRefund).Find(&credited).Error)
		require.Len(t, credited, 3, "只有注册用户退到余额")
	})
}

func TestReplaceAndRefundTogetherHaveOneOutcome(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		supplier := f.supplier(t, admin, "alpha")
		f.listed(t, admin, supplier, "acct1")
		f.listed(t, admin, supplier, "acct2")
		order, bought := f.bought(t, f.member(t, "buyer@example.com"), 1)
		id := f.opened(t, admin, bought[0])
		replies := concurrently(6, func(i int) reply {
			switch i % 3 {
			case 0:
				return f.resolve(t, admin, id, "replace", nil)
			case 1:
				return f.resolve(t, admin, id, "refund", map[string]any{"kind": "warranty", "no_replace_reason": "买家坚持退款"})
			default:
				return f.resolve(t, admin, id, "reject", nil)
			}
		})
		require.Equal(t, 1, succeeded(replies))
		current, rows := f.loadOrder(t, order.OrderNo), f.deliveries(t, order)
		switch rows[0].Status {
		case supplydomain.DeliveryStatusReplaced:
			require.Len(t, rows, 2)
			require.True(t, current.RefundedAmount.IsZero())
			require.Zero(t, f.stock(t))
		case supplydomain.DeliveryStatusRefunded:
			require.Len(t, rows, 1)
			require.True(t, current.RefundedAmount.Equal(bought[0].PaidAmount.Decimal))
			require.EqualValues(t, 1, f.stock(t))
		default:
			require.Len(t, rows, 1)
			require.True(t, current.RefundedAmount.IsZero())
			require.EqualValues(t, 1, f.stock(t))
		}
	})
}

func TestReplacementCompetesWithCheckoutForTheLastAccount(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		supplier := f.supplier(t, admin, "alpha")
		f.listed(t, admin, supplier, "acct1")
		_, bought := f.bought(t, f.member(t, "first@example.com"), 1)
		f.listed(t, admin, supplier, "acct2")
		id := f.opened(t, admin, bought[0])
		member := f.member(t, "second@example.com")
		replies := concurrently(4, func(i int) reply {
			if i%2 == 0 {
				return f.resolve(t, admin, id, "replace", nil)
			}
			return f.order(member, f.sku.ID, 1)
		})
		require.Equal(t, 1, succeeded(replies), "最后一个号只能给一方")
		require.Zero(t, f.stock(t))
	})
}

func TestRedeliverAfterCredentialsAreRepaired(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin, support := f.superAdmin(t, "admin"), f.admin(t, "support", false, "support")
		supplier := f.supplier(t, admin, "alpha")
		item := f.listed(t, admin, supplier, "acct1")
		f.listed(t, admin, supplier, "acct2")
		member := f.member(t, "buyer@example.com")
		order := f.placed(t, member, 1)
		original := f.itemRow(t, item).CredentialCipher
		damage := func(cipher string) {
			require.NoError(t, f.db.Model(&supplydomain.Item{}).Where("id = ?", item["id"]).Update("credential_cipher", cipher).Error)
		}
		damage("not-a-cipher")
		f.paid(t, order)
		child := order.Children[0].ID
		_, err := f.c.FulfillmentService.CreateAuto(child)
		require.Error(t, err)

		redeliver := func(reason string) reply {
			return f.call(t, support, http.MethodPost, fmt.Sprintf("/admin/orders/%d/redeliver-accounts", child), map[string]any{"reason": reason})
		}
		require.Contains(t, redeliver("修复").Msg, "仍然无法读取")
		require.Empty(t, f.deliveries(t, order), "不能改发别的号")
		damage(original)
		require.Equal(t, 400, redeliver(" ").StatusCode)
		require.Equal(t, 1, succeeded(concurrently(4, func(int) reply { return redeliver("密钥已恢复") })))

		rows := f.deliveries(t, order)
		require.Len(t, rows, 1)
		require.EqualValues(t, item["id"], rows[0].ItemID)
		require.Equal(t, "密钥已恢复", rows[0].RedeliverReason)
		require.NotNil(t, rows[0].RedeliveredBy)
		require.EqualValues(t, 1, f.stock(t))
	})
}

func TestScreenshotsAreEncryptedAndExplicitlyGranted(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin, support := f.superAdmin(t, "admin"), f.admin(t, "support", false, "support")
		f.listed(t, admin, f.supplier(t, admin, "alpha"), "acct1")
		_, bought := f.bought(t, guest("guest@example.com"), 1)
		id := f.opened(t, support, bought[0])

		var stored supplydomain.Screenshot
		require.NoError(t, f.db.First(&stored).Error)
		require.NotContains(t, string(stored.ContentCipher), screenshotMarker)
		path := fmt.Sprintf("/admin/account-after-sales/%d/screenshots/%d", id, stored.ID)
		shown := f.call(t, support, http.MethodGet, path, nil)
		require.Contains(t, shown.raw, screenshotMarker)
		require.Equal(t, "no-store", shown.http.Header().Get("Cache-Control"))
		require.Equal(t, 404, f.call(t, support, http.MethodGet, fmt.Sprintf("/admin/account-after-sales/%d/screenshots/%d", id+1, stored.ID), nil).StatusCode)

		wildcard, err := f.c.AuthzService.EnsureRole("wildcard")
		require.NoError(t, err)
		require.NoError(t, f.c.AuthzService.GrantRolePolicy(wildcard, "/admin/*", "*"))
		other := f.admin(t, "wildcard", false, "wildcard")
		require.Equal(t, http.StatusForbidden, f.call(t, other, http.MethodGet, path, nil).StatusCode)

		// 客服换号与查看售后都不接触凭据原文，也不能查看原文。
		detail := f.call(t, support, http.MethodGet, fmt.Sprintf("/admin/account-after-sales/%d", id), nil)
		requireNoCredentials(t, detail.raw, "acct1", "售后详情")
		require.Equal(t, http.StatusForbidden, f.call(t, support, http.MethodPost, fmt.Sprintf("/admin/supply/items/%d/reveal", bought[0].ItemID), map[string]any{"reason": "x"}).StatusCode)
	})
}

func TestCheckoutSaysOutOfStock(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		f.listed(t, admin, f.supplier(t, admin, "alpha"), "acct1")
		for _, b := range []buyer{f.member(t, "buyer@example.com"), guest("guest@example.com")} {
			refused := f.order(b, f.sku.ID, 2)
			require.Equal(t, 400, refused.StatusCode)
			require.Equal(t, "库存不足", refused.Msg)
		}
	})
}

// 引入交付记录之前已交付的订单：升级时补写记录；已全额退款的不再给出凭据。
func TestMigrationBackfillsDeliveries(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		supplier := f.supplier(t, admin, "alpha")
		for _, name := range []string{"acct1", "acct2", "acct3"} {
			f.listed(t, admin, supplier, name)
		}
		visitor := guest("guest@example.com")
		kept, before := f.bought(t, visitor, 2)
		refunded, _ := f.bought(t, visitor, 1)
		require.NoError(t, f.db.Exec("DELETE FROM account_deliveries").Error)
		require.NoError(t, f.db.Model(&orderdomain.Order{}).Where("id = ?", refunded.Children[0].ID).Update("status", constants.OrderStatusRefunded).Error)

		require.NoError(t, f.migrate())
		require.NoError(t, f.migrate())
		after := f.deliveries(t, kept)
		require.Len(t, after, 2)
		for i := range after {
			require.Equal(t, before[i].ItemID, after[i].ItemID)
			require.Equal(t, before[i].PaidAmount.String(), after[i].PaidAmount.String())
			require.WithinDuration(t, before[i].DeliveredAt, after[i].DeliveredAt, time.Second)
			require.Equal(t, supplydomain.DeliveryStatusActive, after[i].Status)
		}
		old := f.deliveries(t, refunded)
		require.Equal(t, supplydomain.RefundKindPrior, old[0].RefundKind)
		payload, err := json.Marshal(deliveredAccounts(t, f.accounts(visitor, refunded)))
		require.NoError(t, err)
		require.NotContains(t, string(payload), "acct3")
	})
}
