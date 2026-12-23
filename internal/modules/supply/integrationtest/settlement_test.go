package integrationtest

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	supplyapp "github.com/dujiao-next/internal/modules/supply/application"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func revealFor(itemID uint) supplyapp.RevealInput {
	return supplyapp.RevealInput{ItemID: itemID, AdminID: 1, AdminUsername: "test", Reason: "测试核对"}
}

func (f *fixture) accrue(t *testing.T) int {
	t.Helper()
	created, err := f.c.SupplySettlementService.Accrue()
	require.NoError(t, err)
	return created
}

func (f *fixture) payables(t *testing.T, s supplierLogin) []map[string]any {
	t.Helper()
	return f.call(t, s.token, http.MethodGet, "/supplier/payables", nil).list(t)
}

func (f *fixture) balance(t *testing.T, s supplierLogin) [3]string {
	t.Helper()
	got := f.call(t, s.token, http.MethodGet, "/supplier/balance", nil).ok(t)
	return [3]string{got["payable"].(string), got["debt"].(string), got["paid"].(string)}
}

func (f *fixture) pay(t *testing.T, token string, s supplierLogin, gross, offset, paid string, payables ...map[string]any) reply {
	t.Helper()
	ids := make([]any, 0, len(payables))
	for _, payable := range payables {
		ids = append(ids, payable["id"])
	}
	return f.call(t, token, http.MethodPost, "/admin/supplier-settlements/payments", map[string]any{
		"supplier_id": s.id, "payable_ids": ids, "gross_amount": gross, "offset_amount": offset, "paid_amount": paid,
		"method": "bank_transfer", "reference": "REF-1", "paid_at": time.Now().Add(-time.Second).Format(time.RFC3339Nano),
	})
}

func (f *fixture) violate(t *testing.T, token string, itemID uint) reply {
	t.Helper()
	return f.call(t, token, http.MethodPost, fmt.Sprintf("/admin/supply/items/%d/violation", itemID),
		map[string]any{"kind": "stolen_account", "reason": "原主申诉", "basis": "平台通知编号 1"})
}

// requireLedgerMatches 用逐条流水重算余额，确认与接口一致。
func (f *fixture) requireLedgerMatches(t *testing.T, s supplierLogin) {
	t.Helper()
	var entries []supplydomain.LedgerEntry
	require.NoError(t, f.db.Where("supplier_id = ?", s.id).Find(&entries).Error)
	payable, debt := decimal.Zero, decimal.Zero
	for _, entry := range entries {
		payable, debt = payable.Add(entry.PayableDelta.Decimal), debt.Add(entry.DebtDelta.Decimal)
	}
	got := f.balance(t, s)
	require.Equal(t, got[0], payable.StringFixed(2))
	require.Equal(t, got[1], debt.StringFixed(2))
}

func TestPayablesAccrueOnlyForAccountsPastWarranty(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		alpha, beta := f.supplier(t, admin, "alpha"), f.supplier(t, admin, "beta")
		for _, name := range []string{"a1", "a2", "a3", "a4"} {
			f.listed(t, admin, alpha, name)
		}
		_, bought := f.bought(t, guest("guest@example.com"), 4)
		f.listed(t, admin, beta, "b1")
		for i := range bought {
			bought[i] = f.age(t, bought[i], 24*time.Hour-time.Minute)
		}
		require.Zero(t, f.accrue(t), "未满 24 小时不生成")

		// 0 换号、1 质保退款、2 客情退款、3 处理中。
		require.Equal(t, 0, f.resolve(t, admin, f.opened(t, admin, bought[0]), "replace", nil).StatusCode)
		require.Equal(t, 0, f.resolve(t, admin, f.opened(t, admin, bought[1]), "refund", map[string]any{"kind": "warranty"}).StatusCode)
		bought[2] = f.age(t, bought[2], time.Hour)
		goodwill := uint(f.register(t, admin, bought[2].ID, bought[2].DeliveredAt.Add(24*time.Hour+time.Second)).ok(t)["id"].(float64))
		require.Equal(t, 0, f.resolve(t, admin, goodwill, "refund", map[string]any{"kind": "goodwill"}).StatusCode)
		open := f.opened(t, admin, bought[3])
		for i := range bought {
			f.age(t, bought[i], time.Hour)
		}
		require.Equal(t, 1, f.accrue(t))
		payables := f.payables(t, alpha)
		require.Len(t, payables, 1)
		require.EqualValues(t, bought[2].ItemID, payables[0]["item_id"], "客情退款不影响应结")
		require.Equal(t, "12.50", payables[0]["amount"])

		require.Equal(t, 0, f.resolve(t, admin, open, "reject", nil).StatusCode)
		require.Equal(t, 1, f.accrue(t), "售后不成立后照常生成")
		require.Zero(t, f.accrue(t), "重复执行不会重复生成")

		// 换上的号按自己的供应商和交付时间计算。
		require.Empty(t, f.payables(t, beta))
		replacement := f.deliveries(t, f.orderOf(t, bought[0].OrderID))[1]
		require.Equal(t, beta.id, replacement.SupplierID)
		f.age(t, replacement, 24*time.Hour)
		require.Equal(t, 1, f.accrue(t))
		require.Len(t, f.payables(t, beta), 1)
		require.Len(t, f.payables(t, alpha), 2, "供应商之间看不到彼此的应结")

		raw := f.call(t, alpha.token, http.MethodGet, "/supplier/payables", nil).raw
		requireNoSalePrice(t, raw)
		for _, hidden := range []string{"order", "guest@example.com", "delivery_id", "DJ20"} {
			require.NotContains(t, raw, hidden)
		}
		require.Equal(t, 403, f.call(t, f.user(t, "plain@example.com"), http.MethodGet, "/supplier/payables", nil).StatusCode)
	})
}

func TestSelfOperatedStockNeverAccrues(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		f.listed(t, admin, f.supplier(t, admin, "alpha"), "acct1")
		_, bought := f.bought(t, guest("guest@example.com"), 1)
		self, err := f.c.SupplyService.SelfSupplier()
		require.NoError(t, err)
		require.NoError(t, f.db.Model(&supplydomain.Delivery{}).Where("id = ?", bought[0].ID).Update("supplier_id", self.ID).Error)
		f.age(t, bought[0], 48*time.Hour)
		require.Zero(t, f.accrue(t))
	})
}

func TestLateAfterSaleVoidsUnpaidAndOwesPaid(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		alpha := f.supplier(t, admin, "alpha")
		f.listed(t, admin, alpha, "a1")
		f.listed(t, admin, alpha, "a2")
		_, bought := f.bought(t, guest("guest@example.com"), 2)
		for i := range bought {
			bought[i] = f.age(t, bought[i], 25*time.Hour)
		}
		require.Equal(t, 2, f.accrue(t))
		payables := f.payables(t, alpha)
		paid := payables[0]
		unpaidDelivery, paidDelivery := bought[0], bought[1]
		if paid["item_id"].(float64) == float64(bought[0].ItemID) {
			unpaidDelivery, paidDelivery = bought[1], bought[0]
		}
		require.Equal(t, 0, f.pay(t, admin, alpha, "12.50", "0", "12.50", paid).StatusCode)

		voided, owed := f.opened(t, admin, unpaidDelivery), f.opened(t, admin, paidDelivery)
		require.Equal(t, [3]string{"0.00", "12.50", "12.50"}, f.balance(t, alpha))
		statuses := map[string]string{}
		for _, payable := range f.payables(t, alpha) {
			statuses[payable["status"].(string)] = payable["cause"].(string)
			require.Empty(t, payable["reason"], "客服填写的售后原因不给供应商看")
		}
		require.Equal(t, map[string]string{"voided": "after_sale", "owed": "after_sale"}, statuses)

		require.Equal(t, 0, f.resolve(t, admin, voided, "reject", nil).StatusCode)
		require.Equal(t, 0, f.resolve(t, admin, owed, "reject", nil).StatusCode)
		require.Equal(t, [3]string{"12.50", "0.00", "12.50"}, f.balance(t, alpha), "售后不成立后恢复")
		f.requireLedgerMatches(t, alpha)
	})
}

func TestViolationDebtIsOffsetByTheNextPayment(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin, finance, reviewer := f.superAdmin(t, "admin"), f.admin(t, "finance", false, "finance"), f.admin(t, "reviewer", false, "operations")
		support := f.admin(t, "support", false, "support")
		alpha, beta := f.supplier(t, admin, "alpha"), f.supplier(t, admin, "beta")
		for _, name := range []string{"a1", "a2", "a3"} {
			f.listed(t, admin, alpha, name)
		}
		_, bought := f.bought(t, guest("guest@example.com"), 3)
		unsold := f.listed(t, admin, alpha, "a4")
		for _, delivery := range bought {
			f.age(t, delivery, 25*time.Hour)
		}
		require.Equal(t, 3, f.accrue(t))
		payables := f.payables(t, alpha)

		for _, token := range []string{support, reviewer} {
			require.Equal(t, http.StatusForbidden, f.pay(t, token, alpha, "12.50", "0", "12.50", payables[0]).StatusCode)
		}
		require.Equal(t, http.StatusForbidden, f.violate(t, finance, bought[0].ItemID).StatusCode)
		require.Equal(t, 400, f.pay(t, finance, beta, "12.50", "0", "12.50", payables[0]).StatusCode, "不能付别家的应结")
		require.Contains(t, f.pay(t, finance, alpha, "12.50", "0", "12.49", payables[0]).Msg, "重新核对金额")

		require.Equal(t, 1, succeeded(concurrently(5, func(int) reply {
			return f.pay(t, finance, alpha, "12.50", "0", "12.50", payables[0])
		})), "重复提交只登记一次")

		itemOf := func(payable map[string]any) uint { return uint(payable["item_id"].(float64)) }
		marked := f.violate(t, reviewer, itemOf(payables[0])).ok(t)
		require.EqualValues(t, 1, marked["owed"])
		require.Contains(t, f.violate(t, reviewer, itemOf(payables[0])).Msg, "已经标记过")
		require.EqualValues(t, 1, f.violate(t, reviewer, itemOf(payables[1])).ok(t)["voided"])
		require.Equal(t, [3]string{"12.50", "12.50", "12.50"}, f.balance(t, alpha))
		require.EqualValues(t, 1, f.violate(t, reviewer, uint(unsold["id"].(float64))).ok(t)["delisted"])
		require.Zero(t, f.stock(t))

		require.Equal(t, 400, f.pay(t, finance, alpha, "12.50", "0", "12.50", payables[2]).StatusCode, "必须抵扣欠款")
		offset := f.pay(t, finance, alpha, "12.50", "12.50", "0", payables[2])
		require.Equal(t, 0, offset.StatusCode, offset.raw)
		require.Equal(t, [3]string{"0.00", "0.00", "12.50"}, f.balance(t, alpha))

		// 冲正抵扣后，应结与欠款都恢复；重复冲正被拒。
		id := uint(offset.ok(t)["id"].(float64))
		reverse := func(int) reply {
			return f.call(t, finance, http.MethodPost, fmt.Sprintf("/admin/supplier-settlements/payments/%d/reverse", id), map[string]any{"reason": "登记错误"})
		}
		require.Equal(t, 1, succeeded(concurrently(4, reverse)))
		require.Equal(t, [3]string{"12.50", "12.50", "12.50"}, f.balance(t, alpha))
		require.Equal(t, 0, f.pay(t, finance, alpha, "12.50", "12.50", "0", payables[2]).StatusCode)
		f.requireLedgerMatches(t, alpha)

		var log string
		for _, payable := range f.payables(t, alpha) {
			log += fmt.Sprint(payable["status"], payable["reason"], ";")
			require.NotContains(t, payable, "basis")
		}
		require.Contains(t, log, "owed原主申诉")
		require.Contains(t, log, "voided原主申诉")
	})
}

// 付款先被抵扣再冲正原付款：供应商最终应收仍然正确。
func TestReversingAPaymentWhoseDebtWasAlreadyOffset(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		alpha := f.supplier(t, admin, "alpha")
		f.listed(t, admin, alpha, "a1")
		f.listed(t, admin, alpha, "a2")
		_, bought := f.bought(t, guest("guest@example.com"), 2)
		for _, delivery := range bought {
			f.age(t, delivery, 25*time.Hour)
		}
		f.accrue(t)
		payables := f.payables(t, alpha)
		first := uint(f.pay(t, admin, alpha, "12.50", "0", "12.50", payables[0]).ok(t)["id"].(float64))
		f.violate(t, admin, uint(payables[0]["item_id"].(float64))).ok(t)
		require.Equal(t, 0, f.pay(t, admin, alpha, "12.50", "12.50", "0", payables[1]).StatusCode)

		// 第一笔其实没有付出去：此前从第二条应结里多扣了 12.50，冲正后应补付。
		require.Equal(t, 0, f.call(t, admin, http.MethodPost, fmt.Sprintf("/admin/supplier-settlements/payments/%d/reverse", first), map[string]any{"reason": "未实际付款"}).StatusCode)
		require.Equal(t, [3]string{"12.50", "0.00", "0.00"}, f.balance(t, alpha))
		require.Equal(t, 0, f.pay(t, admin, alpha, "12.50", "0", "12.50", payables[0]).StatusCode)
		f.requireLedgerMatches(t, alpha)
	})
}

func TestSettlementRacesEndConsistently(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		alpha := f.supplier(t, admin, "alpha")
		f.listed(t, admin, alpha, "a1")
		f.listed(t, admin, alpha, "a2")
		_, bought := f.bought(t, guest("guest@example.com"), 2)
		for i := range bought {
			bought[i] = f.age(t, bought[i], 25*time.Hour)
		}

		// 售后登记与应结生成同时进行：无论谁先，结果都没有应付余额。
		concurrently(4, func(i int) reply {
			if i == 0 {
				return f.register(t, admin, bought[0].ID, bought[0].DeliveredAt)
			}
			_, err := f.c.SupplySettlementService.Accrue()
			require.NoError(t, err)
			return reply{http: nil, StatusCode: 1}
		})
		f.accrue(t)
		require.Equal(t, [3]string{"12.50", "0.00", "0.00"}, f.balance(t, alpha))

		// 付款登记与违规标记同时进行：要么付款后记欠款，要么作废后付款失败。
		var target map[string]any
		for _, payable := range f.payables(t, alpha) {
			if payable["status"] == "unpaid" {
				target = payable
			}
		}
		replies := concurrently(2, func(i int) reply {
			if i == 0 {
				return f.pay(t, admin, alpha, "12.50", "0", "12.50", target)
			}
			return f.violate(t, admin, uint(target["item_id"].(float64)))
		})
		require.Equal(t, 0, replies[1].StatusCode, replies[1].raw)
		if replies[0].StatusCode == 0 {
			require.Equal(t, [3]string{"0.00", "12.50", "12.50"}, f.balance(t, alpha))
		} else {
			require.Equal(t, [3]string{"0.00", "0.00", "0.00"}, f.balance(t, alpha))
		}
		f.requireLedgerMatches(t, alpha)
	})
}

func TestBatchViolationMarksEveryAccount(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		alpha := f.supplier(t, admin, "alpha")
		items := make([]map[string]any, 0, 3)
		for _, name := range []string{"a1", "a2", "a3"} {
			items = append(items, map[string]any{"values": credentials(name), "supply_price": "12.50", "payment_proof_id": f.proof(t, alpha.token, "/supplier")})
		}
		batchID, rowErrors := f.call(t, alpha.token, http.MethodPost, "/supplier/batches",
			map[string]any{"spec_id": f.specID, "source_declared": true, "items": items}).submitted(t)
		require.Empty(t, rowErrors)
		for _, item := range f.call(t, alpha.token, http.MethodGet, fmt.Sprintf("/supplier/items?batch_id=%d", batchID), nil).list(t)[1:] {
			require.Equal(t, 0, f.call(t, admin, http.MethodPost, itemPath("/admin/supply", item, "/approve"), approval(item)).StatusCode)
		}
		f.bought(t, guest("guest@example.com"), 1)

		path := fmt.Sprintf("/admin/supply/batches/%d/violation", batchID)
		require.Contains(t, f.call(t, admin, http.MethodPost, path, map[string]any{"kind": "fake_proof", "reason": "凭证伪造"}).Msg, "必须填写原因")
		result := f.call(t, admin, http.MethodPost, path, map[string]any{"kind": "fake_proof", "reason": "凭证伪造", "basis": "核对记录"}).ok(t)
		require.EqualValues(t, 3, result["marked"])
		require.EqualValues(t, 2, result["delisted"], "一个待审、一个在售下架，已售的保留")
		require.NoError(t, f.db.Exec("UPDATE account_deliveries SET delivered_at = ?", time.Now().Add(-48*time.Hour).UTC()).Error)
		require.Zero(t, f.accrue(t), "违规的号不产生应结")
	})
}
