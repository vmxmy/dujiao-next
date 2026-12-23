package integrationtest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dujiao-next/internal/constants"
	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	supplyapp "github.com/dujiao-next/internal/modules/supply/application"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"

	"github.com/stretchr/testify/require"
)

func itemID(item map[string]any) uint { return uint(item["id"].(float64)) }

func (f *fixture) holds(t *testing.T, token string) []map[string]any {
	t.Helper()
	return f.call(t, token, http.MethodGet, "/admin/account-delivery-holds", nil).list(t)
}

func (f *fixture) revoke(t *testing.T, token string, id uint) reply {
	t.Helper()
	return f.call(t, token, http.MethodPost, fmt.Sprintf("/admin/supply/items/%d/revoke-violation", id), map[string]any{"reason": "复核后确认误标"})
}

// autoDeliver 执行 worker 的自动交付，返回是否交付成功。
func (f *fixture) autoDeliver(order *orderdomain.Order) error {
	_, err := f.c.FulfillmentService.CreateAuto(order.Children[0].ID)
	return err
}

func TestPaidOrderSwapsOutViolatingAccounts(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		alpha, beta := f.supplier(t, admin, "alpha"), f.supplier(t, admin, "beta")
		good, stolen := f.listed(t, admin, alpha, "good"), f.listed(t, admin, alpha, "stolen")
		member := f.member(t, "buyer@example.com")
		order := f.placed(t, member, 2)
		require.EqualValues(t, 1, f.violate(t, admin, itemID(stolen)).ok(t)["pending"])
		fresh := f.listed(t, admin, beta, "fresh")
		f.paid(t, order)
		require.NoError(t, f.autoDeliver(order))

		rows := f.deliveries(t, order)
		require.Len(t, rows, 2)
		require.ElementsMatch(t, []uint{itemID(good), itemID(fresh)}, []uint{rows[0].ItemID, rows[1].ItemID})
		require.NotContains(t, f.accounts(member, order).raw, "stolen-login@example.com")
		require.Equal(t, "delisted", f.itemRow(t, stolen).Status)
		require.Zero(t, f.stock(t))

		var swapped supplydomain.Delivery
		for _, row := range rows {
			require.Nil(t, row.ReplacesID)
			if row.ItemID == itemID(fresh) {
				swapped = row
			}
		}
		require.Equal(t, beta.id, swapped.SupplierID)

		// 拦截改发不占用买家的换号机会。
		f.listed(t, admin, beta, "spare")
		require.Equal(t, 0, f.resolve(t, admin, f.opened(t, admin, swapped), "replace", nil).StatusCode)

		for _, row := range f.deliveries(t, order) {
			f.age(t, row, 25*time.Hour)
		}
		f.accrue(t)
		require.Len(t, f.payables(t, alpha), 1)
		require.EqualValues(t, good["id"], f.payables(t, alpha)[0]["item_id"])
		require.Len(t, f.payables(t, beta), 1, "换掉的 fresh 不结算，换上的 spare 结算")
	})
}

func TestViolatingOrderWaitsAsAWholeWhenStockIsShort(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin, support := f.superAdmin(t, "admin"), f.admin(t, "support", false, "support")
		alpha := f.supplier(t, admin, "alpha")
		items := []map[string]any{f.listed(t, admin, alpha, "s1"), f.listed(t, admin, alpha, "s2"), f.listed(t, admin, alpha, "ok")}
		member := f.member(t, "buyer@example.com")
		order := f.placed(t, member, 3)
		f.violate(t, admin, itemID(items[0])).ok(t)
		f.violate(t, admin, itemID(items[1])).ok(t)
		f.listed(t, admin, alpha, "n1")
		f.paid(t, order)

		requireHeld := func() {
			t.Helper()
			require.Error(t, f.autoDeliver(order))
			require.Empty(t, f.deliveries(t, order), "不能部分交付")
			require.Zero(t, f.count(t, "fulfillments"))
			require.EqualValues(t, 1, f.stock(t), "不够换时不占用库存")
			require.Equal(t, constants.OrderStatusPaid, f.loadOrder(t, order.OrderNo).Children[0].Status)
			held := f.holds(t, support)
			require.Len(t, held, 1)
			require.EqualValues(t, order.Children[0].ID, held[0]["order_id"])
			require.Equal(t, "violation_out_of_stock", held[0]["reason"])
		}
		requireHeld()
		requireHeld()
		redeliver := func(int) reply {
			return f.call(t, support, http.MethodPost, fmt.Sprintf("/admin/orders/%d/redeliver-accounts", order.Children[0].ID), map[string]any{"reason": "已补货"})
		}
		require.Contains(t, redeliver(0).Msg, "没有可售库存")

		f.listed(t, admin, alpha, "n2")
		require.Equal(t, 1, succeeded(concurrently(4, redeliver)))
		require.Len(t, f.deliveries(t, order), 3)
		require.Len(t, deliveredAccounts(t, f.accounts(member, order)), 3)
		require.Empty(t, f.holds(t, support))
		require.Zero(t, f.stock(t))
	})
}

func TestSupportRefundsAHeldOrderInFull(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin, support := f.superAdmin(t, "admin"), f.admin(t, "support", false, "support")
		alpha := f.supplier(t, admin, "alpha")
		for _, b := range []buyer{f.member(t, "buyer@example.com"), guest("guest@example.com")} {
			name := "m"
			if b.token == "" {
				name = "g"
			}
			stolen, good := f.listed(t, admin, alpha, name+"-stolen"), f.listed(t, admin, alpha, name+"-good")
			order := f.placed(t, b, 2)
			refund := func(int) reply {
				return f.call(t, support, http.MethodPost, fmt.Sprintf("/admin/orders/%d/refund-held-accounts", order.Children[0].ID), map[string]any{"reason": "无货，全额退款"})
			}
			f.paid(t, order)
			require.Equal(t, 400, refund(0).StatusCode, "没有待处理交付的订单不能走这里")
			f.violate(t, admin, itemID(stolen)).ok(t)
			require.Error(t, f.autoDeliver(order))

			require.Equal(t, 1, succeeded(concurrently(4, refund)))
			current := f.loadOrder(t, order.OrderNo)
			require.True(t, current.RefundedAmount.Equal(current.TotalAmount.Decimal))
			require.Equal(t, constants.OrderStatusRefunded, current.Children[0].Status)
			require.Empty(t, f.holds(t, support))
			require.Equal(t, "delisted", f.itemRow(t, stolen).Status)
			require.Equal(t, "on_sale", f.supplierItem(t, alpha, good)["sale_status"], "没有问题的号放回可售")
			require.Error(t, f.autoDeliver(order))
			require.Equal(t, 0, f.call(t, admin, http.MethodPost, itemPath("/admin/supply", good, "/delist"), map[string]any{"reason": "清场"}).StatusCode)
		}
	})
}

func TestPlainPendingDelistIsStillDelivered(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		alpha := f.supplier(t, admin, "alpha")
		item := f.listed(t, admin, alpha, "a1")
		order := f.placed(t, guest("guest@example.com"), 1)
		require.EqualValues(t, 1, f.call(t, admin, http.MethodPost, itemPath("/admin/supply", item, "/delist"), map[string]any{"reason": "普通下架"}).ok(t)["pending"])
		f.listed(t, admin, alpha, "a2")
		f.paid(t, order)
		require.NoError(t, f.autoDeliver(order))
		require.Equal(t, itemID(item), f.deliveries(t, order)[0].ItemID)
	})
}

// 标记违规与交付同时进行：要么先交付、该号按已售处理，要么先标记、买家拿到别的号。
func TestMarkingRacesWithDelivery(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		alpha, beta := f.supplier(t, admin, "alpha"), f.supplier(t, admin, "beta")
		for round := range 6 {
			name := "r" + strconv.Itoa(round)
			stolen := f.listed(t, admin, alpha, name+"x")
			order := f.placed(t, guest("guest@example.com"), 1)
			spare := f.listed(t, admin, beta, name+"y")
			f.paid(t, order)
			var deliverErr error
			var marked reply
			concurrently(2, func(i int) reply {
				if i == 0 {
					deliverErr = f.autoDeliver(order)
				} else {
					marked = f.violate(t, admin, itemID(stolen))
				}
				return reply{StatusCode: 1}
			})
			require.NoError(t, deliverErr)
			rows := f.deliveries(t, order)
			require.Len(t, rows, 1)
			if rows[0].ItemID == itemID(stolen) {
				require.EqualValues(t, 0, marked.ok(t)["pending"], "先交付时按已售处理")
				require.Equal(t, 0, f.call(t, admin, http.MethodPost, itemPath("/admin/supply", spare, "/delist"), map[string]any{"reason": "清场"}).StatusCode)
			} else {
				require.Equal(t, itemID(spare), rows[0].ItemID)
				require.EqualValues(t, 1, marked.ok(t)["pending"])
			}
		}
	})
}

func TestTwoOrdersCompeteForTheLastSubstitute(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		alpha := f.supplier(t, admin, "alpha")
		orders := make([]*orderdomain.Order, 0, 2)
		for _, name := range []string{"x1", "x2"} {
			item := f.listed(t, admin, alpha, name)
			order := f.placed(t, guest("guest@example.com"), 1)
			f.paid(t, order)
			f.violate(t, admin, itemID(item)).ok(t)
			orders = append(orders, order)
		}
		f.listed(t, admin, alpha, "last")
		results := make([]error, 2)
		concurrently(2, func(i int) reply { results[i] = f.autoDeliver(orders[i]); return reply{StatusCode: 1} })
		require.True(t, (results[0] == nil) != (results[1] == nil), "%v", results)
		require.EqualValues(t, 1, f.count(t, "account_deliveries"))
		require.Len(t, f.holds(t, admin), 1)
	})
}

func TestOnlySuperAdminRevokesViolations(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		item := f.listed(t, admin, f.supplier(t, admin, "alpha"), "a1")
		f.violate(t, admin, itemID(item)).ok(t)

		role, err := f.c.AuthzService.EnsureRole("everything")
		require.NoError(t, err)
		require.NoError(t, f.c.AuthzService.GrantRolePolicy(role, "/admin/*", "*"))
		require.NoError(t, f.c.AuthzService.GrantRolePolicy(role, "/admin/supply/items/:id/revoke-violation", "POST"))
		for _, name := range []string{"operations", "system_admin", "finance", "support", "everything"} {
			require.Equal(t, http.StatusForbidden, f.revoke(t, f.admin(t, "u-"+name, false, name), itemID(item)).StatusCode, name)
		}
		blank := f.call(t, admin, http.MethodPost, itemPath("/admin/supply", item, "/revoke-violation"), map[string]any{"reason": " "})
		require.Contains(t, blank.Msg, "必须填写原因")

		require.Equal(t, 1, succeeded(concurrently(5, func(int) reply { return f.revoke(t, admin, itemID(item)) })))
		detail := f.call(t, admin, http.MethodGet, itemPath("/admin/supply", item, ""), nil).ok(t)
		require.Nil(t, detail["violation"])
		history := detail["violation_history"].([]any)
		require.Len(t, history, 1)
		record := history[0].(map[string]any)
		require.Equal(t, "复核后确认误标", record["revoke_reason"])
		require.NotNil(t, record["revoked_by"])
		require.NotNil(t, record["revoked_at"])
		require.Equal(t, "delisted", detail["status"], "撤销后不自动重新上架")
		require.Zero(t, f.stock(t))
		require.EqualValues(t, 1, f.violate(t, admin, itemID(item)).ok(t)["marked"], "撤销后可以重新标记")
	})
}

func TestRevokingRestoresPayablesWithNewEntries(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		alpha := f.supplier(t, admin, "alpha")
		for i := range 5 {
			f.listed(t, admin, alpha, "a"+strconv.Itoa(i))
		}
		_, bought := f.bought(t, guest("guest@example.com"), 5)
		for i := range bought {
			bought[i] = f.age(t, bought[i], 25*time.Hour)
		}
		require.Equal(t, 5, f.accrue(t))
		payableOf := func(delivery supplydomain.Delivery) map[string]any {
			for _, payable := range f.payables(t, alpha) {
				if payable["item_id"].(float64) == float64(delivery.ItemID) {
					return payable
				}
			}
			return nil
		}
		// 0 未付、1 已付、2 已质保退款、3 已换号、4 客情退款。
		require.Equal(t, 0, f.pay(t, admin, alpha, "12.50", "0", "12.50", payableOf(bought[1])).StatusCode)
		require.Equal(t, 0, f.resolve(t, admin, f.opened(t, admin, bought[2]), "refund", map[string]any{"kind": "warranty"}).StatusCode)
		spare := f.supplier(t, admin, "spare")
		f.listed(t, admin, spare, "s1")
		require.Equal(t, 0, f.resolve(t, admin, f.opened(t, admin, bought[3]), "replace", nil).StatusCode)
		goodwill := uint(f.register(t, admin, bought[4].ID, bought[4].DeliveredAt.Add(24*time.Hour+time.Second)).ok(t)["id"].(float64))
		require.Equal(t, 0, f.resolve(t, admin, goodwill, "refund", map[string]any{"kind": "goodwill"}).StatusCode)

		for _, delivery := range bought {
			f.violate(t, admin, delivery.ItemID).ok(t)
		}
		require.Equal(t, [3]string{"0.00", "12.50", "12.50"}, f.balance(t, alpha))
		var before []supplydomain.LedgerEntry
		require.NoError(t, f.db.Order("id").Find(&before).Error)

		for _, delivery := range bought {
			require.Equal(t, 1, succeeded(concurrently(3, func(int) reply { return f.revoke(t, admin, delivery.ItemID) })))
		}
		require.Equal(t, [3]string{"25.00", "0.00", "12.50"}, f.balance(t, alpha), "未付与客情退款的恢复，已付的欠款抵消")
		for i, want := range []string{"unpaid", "paid", "voided", "voided", "unpaid"} {
			require.Equal(t, want, payableOf(bought[i])["status"], "bought[%d]", i)
		}
		var after []supplydomain.LedgerEntry
		require.NoError(t, f.db.Order("id").Limit(len(before)).Find(&after).Error)
		require.Equal(t, before, after, "旧流水不改写")
		f.requireLedgerMatches(t, alpha)
	})
}

// 违规与质保售后先后撤回同一条应结时，只有两个理由都消失才恢复。
func TestRevokingWhileAnAfterSaleIsOpen(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		alpha := f.supplier(t, admin, "alpha")
		f.listed(t, admin, alpha, "a1")
		f.listed(t, admin, alpha, "a2")
		_, bought := f.bought(t, guest("guest@example.com"), 2)
		for i := range bought {
			bought[i] = f.age(t, bought[i], 25*time.Hour)
		}
		f.accrue(t)
		voided := [3]string{"0.00", "0.00", "0.00"}

		// 先违规、后登记，撤销违规时售后仍在处理。
		f.violate(t, admin, bought[0].ItemID).ok(t)
		first := f.opened(t, admin, bought[0])
		// 先登记、后违规，售后先被驳回。
		second := f.opened(t, admin, bought[1])
		f.violate(t, admin, bought[1].ItemID).ok(t)
		require.Equal(t, 0, f.resolve(t, admin, second, "reject", nil).StatusCode)
		require.Equal(t, voided, f.balance(t, alpha))

		f.revoke(t, admin, bought[0].ItemID).ok(t)
		require.Equal(t, voided, f.balance(t, alpha), "售后处理中不恢复")
		f.revoke(t, admin, bought[1].ItemID).ok(t)
		require.Equal(t, "12.50", f.balance(t, alpha)[0])
		require.Equal(t, 0, f.resolve(t, admin, first, "reject", nil).StatusCode)
		require.Equal(t, "25.00", f.balance(t, alpha)[0])
		f.requireLedgerMatches(t, alpha)
	})
}

func TestViolatingIdentitiesCannotBeSubmittedAgain(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		alpha, beta := f.supplier(t, admin, "alpha"), f.supplier(t, admin, "beta")
		submit := func(s supplierLogin, login, email string) []rowError {
			values := credentials("fresh" + strconv.FormatInt(f.proofNo.Add(1), 10))
			if login != "" {
				values["login_account"] = login + "-login@example.com"
			}
			if email != "" {
				values["primary_email"] = email + "-mail@example.com"
			}
			_, rowErrors := f.call(t, s.token, http.MethodPost, "/supplier/batches", f.submitBody(f.proof(t, s.token, "/supplier"), values)).submitted(t)
			return rowErrors
		}
		requireRefused := func(name string) {
			t.Helper()
			for _, s := range []supplierLogin{alpha, beta} {
				for _, rowErrors := range [][]rowError{submit(s, name, ""), submit(s, "", name)} {
					require.Len(t, rowErrors, 1)
					require.Equal(t, "not_accepted", rowErrors[0].Code)
					require.Equal(t, "不能录入", rowErrors[0].Message, "不说明原因或归属")
				}
			}
		}

		sold := f.listed(t, admin, alpha, "sold")
		f.bought(t, guest("guest@example.com"), 1)
		unsold := f.listed(t, admin, alpha, "unsold")
		f.violate(t, admin, itemID(sold)).ok(t)
		f.violate(t, admin, itemID(unsold)).ok(t)
		pending := f.submitted(t, alpha, "batch")
		require.Equal(t, 0, f.call(t, admin, http.MethodPost, fmt.Sprintf("/admin/supply/batches/%.0f/violation", pending["batch_id"]),
			map[string]any{"kind": "fake_proof", "reason": "凭证伪造", "basis": "核对"}).StatusCode)
		requireRefused("sold")
		requireRefused("unsold")
		requireRefused("batch")

		// 标记前已经用同一邮箱换号提交的，也不能再通过审核。
		rejected := f.submitted(t, alpha, "twice")
		require.Equal(t, 0, f.call(t, admin, http.MethodPost, itemPath("/admin/supply", rejected, "/reject"), map[string]any{"revision": rejected["revision"], "reason": "资料不全"}).StatusCode)
		again := f.submitted(t, beta, "twice")
		f.violate(t, admin, itemID(rejected)).ok(t)
		require.Equal(t, 400, f.call(t, admin, http.MethodPost, itemPath("/admin/supply", again, "/approve"), approval(again)).StatusCode)

		require.NoError(t, f.db.Model(&supplydomain.Item{}).Where("closed_at IS NOT NULL").Update("closed_at", time.Now().Add(-31*24*time.Hour).UTC()).Error)
		_, err := f.c.SupplyService.RunMaintenance()
		require.NoError(t, err)
		require.NotNil(t, f.itemRow(t, unsold).PurgedAt)
		requireRefused("unsold")

		f.revoke(t, admin, itemID(sold)).ok(t)
		f.revoke(t, admin, itemID(unsold)).ok(t)
		require.Equal(t, "duplicate", submit(beta, "sold", "")[0].Code, "已售的号仍按原有规则去重")
		require.Empty(t, submit(beta, "unsold", "unsold"))
	})
}

func TestRefundingDespiteStockNeedsAReason(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		alpha := f.supplier(t, admin, "alpha")
		for _, name := range []string{"a1", "a2", "a3"} {
			f.listed(t, admin, alpha, name)
		}
		visitor := guest("guest@example.com")
		order, bought := f.bought(t, visitor, 2)
		id := f.opened(t, admin, bought[0])
		refused := f.resolve(t, admin, id, "refund", map[string]any{"kind": "warranty"})
		require.Equal(t, 400, refused.StatusCode)
		require.Contains(t, refused.Msg, "没有换号的原因")
		require.Equal(t, 0, f.resolve(t, admin, id, "refund", map[string]any{"kind": "warranty", "no_replace_reason": "买家坚持退款"}).StatusCode)
		detail := f.call(t, admin, http.MethodGet, fmt.Sprintf("/admin/account-after-sales/%d", id), nil).ok(t)
		require.Equal(t, "买家坚持退款", detail["no_replace_reason"])
		for _, visible := range []reply{
			f.as(visitor, http.MethodGet, "/orders/"+order.OrderNo, nil), f.accounts(visitor, order),
			f.call(t, alpha.token, http.MethodGet, "/supplier/items", nil), f.call(t, alpha.token, http.MethodGet, "/supplier/payables", nil),
		} {
			require.Equal(t, 0, visible.StatusCode, visible.raw)
			require.NotContains(t, visible.raw, "买家坚持退款")
		}

		// 换掉第二个号用尽库存后，换上的号再次失败时无货，也不能再换，不要求填写。
		require.Equal(t, 0, f.resolve(t, admin, f.opened(t, admin, bought[1]), "replace", nil).StatusCode)
		replacement := f.deliveries(t, order)[2]
		f.listed(t, admin, alpha, "a4")
		require.Equal(t, 0, f.resolve(t, admin, f.opened(t, admin, replacement), "refund", map[string]any{"kind": "warranty"}).StatusCode, "换上的号只能退款")

		_, last := f.bought(t, visitor, 1)
		require.Zero(t, f.stock(t))
		require.Equal(t, 0, f.resolve(t, admin, f.opened(t, admin, last[0]), "refund", map[string]any{"kind": "warranty"}).StatusCode, "无货时不要求")
	})
}

// alertCounter 记录交付被扣住的告警次数，其余行为不变。
type alertCounter struct {
	*supplyapp.Service
	held atomic.Int64
}

func (a *alertCounter) AlertDeliveryHeld(orderNo string) {
	a.held.Add(1)
	a.Service.AlertDeliveryHeld(orderNo)
}

// 一次买两个规格：被扣住的规格单独待处理，另一个照常交付，买家看得出整单没有完成。
func TestBuyerSeesTheHeldPartAsProcessing(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		alerts := &alertCounter{Service: f.c.SupplyService}
		f.c.FulfillmentService.SetAccountDelivery(alerts)
		alpha := f.supplier(t, admin, "alpha")
		second := productdomain.ProductSKU{ProductID: f.product.ID, SKUCode: "SECOND", SpecValuesJSON: jsonmap.JSON{"zh-CN": "Max 月付"}, PriceAmount: f.sku.PriceAmount, IsActive: true}
		require.NoError(t, f.db.Create(&second).Error)
		stolen := f.listed(t, admin, alpha, "stolen")
		firstSpec := f.specID
		f.specID = uint(f.call(t, admin, http.MethodPost, "/admin/supply/specs", map[string]any{
			"product_id": f.product.ID, "sku_id": second.ID, "account_type_code": "claude", "enabled": true,
		}).ok(t)["id"].(float64))
		f.listed(t, admin, alpha, "other")
		f.specID = firstSpec

		visitor := guest("guest@example.com")
		created := f.as(visitor, http.MethodPost, "/orders", map[string]any{
			"email": visitor.email, "order_password": visitor.password, "items": []map[string]any{
				{"product_id": f.product.ID, "sku_id": f.sku.ID, "quantity": 1}, {"product_id": f.product.ID, "sku_id": second.ID, "quantity": 1},
			},
		}).ok(t)
		order := f.loadOrder(t, created["order_no"].(string))
		require.Len(t, order.Children, 2)
		f.violate(t, admin, itemID(stolen)).ok(t)
		f.paid(t, order)
		delivered := 0
		for range 2 {
			for _, child := range order.Children {
				if _, err := f.c.FulfillmentService.CreateAuto(child.ID); err == nil {
					delivered++
				}
			}
		}
		require.Equal(t, 1, delivered)
		require.EqualValues(t, 1, alerts.held.Load(), "同一订单只告警一次")

		statuses := func(path string) (string, []string) {
			reply := f.as(visitor, http.MethodGet, path, nil)
			var shown struct {
				Status   string `json:"status"`
				Children []struct {
					Status string `json:"status"`
				} `json:"children"`
			}
			raw := reply.Data
			if raw[0] == '[' {
				raw = raw[1 : len(raw)-1]
			}
			require.NoError(t, json.Unmarshal(raw, &shown), reply.raw)
			children := make([]string, 0, 2)
			for _, child := range shown.Children {
				children = append(children, child.Status)
			}
			return shown.Status, children
		}
		for _, path := range []string{"/orders/" + order.OrderNo, "/orders", "/orders?order_no=" + order.OrderNo} {
			parent, children := statuses(path)
			require.Equal(t, constants.OrderStatusPartiallyDelivered, parent, path)
			require.ElementsMatch(t, []string{constants.OrderStatusFulfilling, constants.OrderStatusCompleted}, children, path)
		}

		// 只退被扣住的部分，已交付的号不受影响。
		held := f.holds(t, admin)
		require.Len(t, held, 1)
		require.Equal(t, 0, f.call(t, admin, http.MethodPost, fmt.Sprintf("/admin/orders/%.0f/refund-held-accounts", held[0]["order_id"]), map[string]any{"reason": "无货"}).StatusCode)
		require.True(t, f.loadOrder(t, order.OrderNo).RefundedAmount.Equal(f.sku.PriceAmount.Decimal))
		require.Contains(t, f.accounts(visitor, order).raw, "other-login@example.com")
		parent, _ := statuses("/orders/" + order.OrderNo)
		require.Equal(t, constants.OrderStatusPartiallyRefunded, parent)
	})
}

// 整单都被扣住时，父订单也显示处理中。
func TestFullyHeldOrderShowsProcessing(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		item := f.listed(t, admin, f.supplier(t, admin, "alpha"), "stolen")
		member := f.member(t, "buyer@example.com")
		order := f.placed(t, member, 1)
		f.violate(t, admin, itemID(item)).ok(t)
		f.paid(t, order)
		require.Error(t, f.autoDeliver(order))
		require.Equal(t, constants.OrderStatusFulfilling, f.as(member, http.MethodGet, "/orders/"+order.OrderNo, nil).ok(t)["status"])
		detail := f.call(t, admin, http.MethodGet, fmt.Sprintf("/admin/orders/%d", order.ID), nil).ok(t)
		require.Equal(t, constants.OrderStatusPaid, detail["status"], "后台仍是已支付")
		require.Len(t, detail["held_orders"], 1)

		// 撤销误标后，原来占用的号可以直接重新交付。
		f.revoke(t, admin, itemID(item)).ok(t)
		require.Equal(t, 0, f.call(t, admin, http.MethodPost, fmt.Sprintf("/admin/orders/%d/redeliver-accounts", order.Children[0].ID), map[string]any{"reason": "误标已撤销"}).StatusCode)
		require.Equal(t, itemID(item), f.deliveries(t, order)[0].ItemID)
	})
}

// 标记违规与再次提交同时进行：不会出现标记已完成、随后又录入成功的情况。
func TestMarkingRacesWithResubmission(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		alpha, beta := f.supplier(t, admin, "alpha"), f.supplier(t, admin, "beta")
		for round := range 5 {
			name := "z" + strconv.Itoa(round)
			item := f.listed(t, admin, alpha, name)
			body := f.submitBody(f.proof(t, beta.token, "/supplier"), credentials(name))
			replies := concurrently(4, func(i int) reply {
				if i == 0 {
					return f.violate(t, admin, itemID(item))
				}
				return f.call(t, beta.token, http.MethodPost, "/supplier/batches", body)
			})
			require.Equal(t, 0, replies[0].StatusCode, replies[0].raw)
			for _, submitted := range replies[1:] {
				batchID, rowErrors := submitted.submitted(t)
				require.Zero(t, batchID)
				require.NotEmpty(t, rowErrors)
			}
		}
	})
}
