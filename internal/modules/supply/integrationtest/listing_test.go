package integrationtest

import (
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	cardsecretapp "github.com/dujiao-next/internal/modules/cardsecret/application"
	cardsecretcontract "github.com/dujiao-next/internal/modules/cardsecret/contract"
	cardsecretdomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
	zovocarddomain "github.com/dujiao-next/internal/modules/zovocard/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"

	"github.com/stretchr/testify/require"
)

func days(count int) time.Time {
	return time.Now().UTC().AddDate(0, 0, count)
}

func (f *fixture) itemRow(t *testing.T, item map[string]any) supplydomain.Item {
	t.Helper()
	var row supplydomain.Item
	require.NoError(t, f.db.First(&row, uint(item["id"].(float64))).Error)
	return row
}

func (f *fixture) maintain(t *testing.T) (expired, purged int) {
	t.Helper()
	report, err := f.c.SupplyService.RunMaintenance()
	require.NoError(t, err)
	return report.Expired, report.Purged
}

func TestConcurrentBuyersGetLastAccountOnce(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		f.listed(t, admin, f.supplier(t, admin, "alpha"), "acct1")
		buyers := make([]buyer, 6)
		for i := range buyers {
			buyers[i] = f.member(t, fmt.Sprintf("buyer%d@example.com", i))
		}
		results := make([]reply, len(buyers))
		var wg sync.WaitGroup
		for i := range buyers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				results[i] = f.order(buyers[i], f.sku.ID, 1)
			}()
		}
		wg.Wait()
		won := 0
		for _, result := range results {
			if result.StatusCode == 0 {
				won++
			}
		}
		require.Equal(t, 1, won)
		require.Zero(t, f.stock(t))
	})
}

func TestDelistingWhileReserved(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		customer := f.member(t, "buyer@example.com")
		reason := map[string]any{"reason": "来源存疑"}
		type scenario struct {
			name   string
			delist func(supplier supplierLogin, item map[string]any) reply
		}
		for _, scenario := range []scenario{
			{"item", func(supplier supplierLogin, item map[string]any) reply {
				require.Equal(t, 0, f.call(t, supplier.token, http.MethodPost, itemPath("/supplier", item, "/delist-request"), reason).StatusCode)
				return f.call(t, admin, http.MethodPost, itemPath("/admin/supply", item, "/delist"), reason)
			}},
			{"batch", func(_ supplierLogin, item map[string]any) reply {
				return f.call(t, admin, http.MethodPost, fmt.Sprintf("/admin/supply/batches/%.0f/delist", item["batch_id"]), reason)
			}},
			{"supplier", func(supplier supplierLogin, _ map[string]any) reply {
				return f.call(t, admin, http.MethodPost, fmt.Sprintf("/admin/supply/suppliers/%d/disable", supplier.id), reason)
			}},
		} {
			supplier := f.supplier(t, admin, "canceled-"+scenario.name)
			item := f.listed(t, admin, supplier, "canceled-"+scenario.name)
			order := f.placed(t, customer, 1)
			result := scenario.delist(supplier, item).ok(t)
			require.EqualValues(t, 1, result["pending"], scenario.name)
			require.EqualValues(t, 0, result["delisted"], scenario.name)
			require.Equal(t, "approved", f.itemRow(t, item).Status)
			require.NotNil(t, f.card(t, item).WithdrawRequestedAt)

			f.expire(t, order)
			row := f.itemRow(t, item)
			require.Zero(t, f.stock(t), "%s: 待下架的号不能回到可售", scenario.name)
			require.Equal(t, "delisted", row.Status, scenario.name)
			require.Equal(t, "来源存疑", row.StatusReason, scenario.name)
			require.NotNil(t, row.ClosedAt, scenario.name)
			require.NotEqual(t, 0, f.order(customer, f.sku.ID, 1).StatusCode, scenario.name)

			// 占用已释放，同一个号可以重新提交。
			next := f.supplier(t, admin, "paid-"+scenario.name)
			again := f.listed(t, admin, next, "canceled-"+scenario.name)
			order = f.placed(t, customer, 1)
			require.EqualValues(t, 1, scenario.delist(next, again).ok(t)["pending"], scenario.name)
			f.paid(t, order)
			f.deliver(t, order)
			require.Contains(t, f.accounts(customer, order).raw, "canceled-"+scenario.name+"-Secret-Pa55", "付款成功后正常交付")
			require.Equal(t, "approved", f.itemRow(t, again).Status)

			// 已售的号不受任何下架影响，也不再占用待处理的申请列表。
			require.Equal(t, 400, f.call(t, admin, http.MethodPost, itemPath("/admin/supply", again, "/delist"), reason).StatusCode)
			f.maintain(t)
			require.Contains(t, f.accounts(customer, order).raw, "Secret-Pa55")
			require.Empty(t, f.call(t, admin, http.MethodGet, "/admin/supply/items?delist_requested=true", nil).list(t))
		}
	})
}

// 订单释放占用与下架同时发生时，无论谁先完成，号都不能留在可售状态。
func TestReleaseRacesWithDelisting(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		supplier := f.supplier(t, admin, "alpha")
		customer := f.member(t, "buyer@example.com")
		for round := range 6 {
			item := f.listed(t, admin, supplier, fmt.Sprintf("race%d", round))
			order := f.placed(t, customer, 1)
			var delisted reply
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				f.expire(t, order)
			}()
			go func() {
				defer wg.Done()
				delisted = f.call(t, admin, http.MethodPost, itemPath("/admin/supply", item, "/delist"), map[string]any{"reason": "下架"})
			}()
			wg.Wait()
			require.Equal(t, 0, delisted.StatusCode, delisted.raw)
			require.Zero(t, f.stock(t))
			require.Equal(t, "delisted", f.itemRow(t, item).Status)
		}
	})
}

func TestExpiringAccountsLeaveSale(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		supplier := f.supplier(t, admin, "alpha")
		customer := f.member(t, "buyer@example.com")
		specPath := fmt.Sprintf("/admin/supply/specs/%d", f.specID)

		// 剩余 7 天以内的号不能通过审核上架。
		soon := credentials("soon")
		soon["subscription_expires_at"] = days(6).Format("2006-01-02")
		delete(soon, "proxy")
		delete(soon, "proxy_expires_at")
		batchID, rowErrors := f.call(t, supplier.token, http.MethodPost, "/supplier/batches",
			f.submitBody(f.proof(t, supplier.token, "/supplier"), soon)).submitted(t)
		require.Empty(t, rowErrors)
		item := f.call(t, supplier.token, http.MethodGet, fmt.Sprintf("/supplier/items?batch_id=%d", batchID), nil).list(t)[0]
		approve := itemPath("/admin/supply", item, "/approve")
		require.Equal(t, 400, f.call(t, admin, http.MethodPost, approve, approval(item)).StatusCode)
		require.Zero(t, f.count(t, "card_secrets"))
		// 天数可以按规格调小，之后可以上架；再调大时已上架的号立即不能下单。
		update := func(value int) reply {
			return f.call(t, admin, http.MethodPut, specPath, map[string]any{"account_type_code": "claude", "enabled": true, "delist_days": value})
		}
		require.Equal(t, 400, update(-1).StatusCode)
		require.Equal(t, 0, update(2).StatusCode)
		require.Equal(t, 0, f.call(t, admin, http.MethodPost, approve, approval(item)).StatusCode)
		require.EqualValues(t, 1, f.stock(t))
		reserved := f.placed(t, customer, 1)
		require.Equal(t, 0, update(7).StatusCode)

		// 占用期间到期：订单超时后直接下架。
		f.expire(t, reserved)
		require.Zero(t, f.stock(t))
		row := f.itemRow(t, item)
		require.Equal(t, "delisted", row.Status)
		require.Equal(t, supplydomain.ReasonExpiring, row.StatusReason)

		// 代理过期同样算临期。定时任务运行之前就不能下单，任务负责把号下架。
		proxied := f.listed(t, admin, supplier, "proxied")
		require.NoError(t, f.db.Model(&cardsecretdomain.Secret{}).Where("id = ?", f.card(t, proxied).ID).Update("sale_ends_at", days(-1)).Error)
		require.Zero(t, f.stock(t))
		require.NotEqual(t, 0, f.order(customer, f.sku.ID, 1).StatusCode)
		require.Equal(t, "pending_delist", f.supplierItem(t, supplier, proxied)["sale_status"])
		expired, _ := f.maintain(t)
		require.Equal(t, 1, expired)
		require.Equal(t, "delisted", f.itemRow(t, proxied).Status)
	})
}

// legacyApproved 还原升级前的状态：已通过但没有上架。
func (f *fixture) legacyApproved(t *testing.T, admin string, supplier supplierLogin, name string) map[string]any {
	t.Helper()
	item := f.listed(t, admin, supplier, name)
	card := f.card(t, item)
	require.NoError(t, f.db.Exec("UPDATE account_items SET card_secret_id = NULL WHERE card_secret_id = ?", card.ID).Error)
	require.NoError(t, f.db.Exec("DELETE FROM card_secrets WHERE id = ?", card.ID).Error)
	return item
}

func TestApprovedBeforeUpgradeIsPublishedByHand(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		supplier := f.supplier(t, admin, "alpha")
		first, second, expired := f.legacyApproved(t, admin, supplier, "old1"), f.legacyApproved(t, admin, supplier, "old2"), f.legacyApproved(t, admin, supplier, "old3")
		require.NoError(t, f.db.Exec("UPDATE account_items SET subscription_expires_at = ? WHERE id = ?", days(3), expired["id"]).Error)

		unlisted := f.call(t, admin, http.MethodGet, "/admin/supply/items?sale_status=unlisted", nil).list(t)
		require.Len(t, unlisted, 3)
		require.Zero(t, f.stock(t))
		result := f.call(t, f.admin(t, "ops", false, "operations"), http.MethodPost, "/admin/supply/items/publish",
			map[string]any{"ids": []any{first["id"], second["id"], expired["id"], first["id"]}}).ok(t)
		require.EqualValues(t, 2, result["published"])
		require.Len(t, result["failures"], 2, "临期与重复提交的逐个报错")
		require.EqualValues(t, 2, f.stock(t))

		count, _ := f.maintain(t)
		require.Equal(t, 1, count)
		require.Equal(t, "delisted", f.itemRow(t, expired).Status)
	})
}

func TestSupplySKUAndCardStockExcludeEachOther(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		supplier := f.supplier(t, admin, "alpha")
		importCards := func(skuID uint) reply {
			return f.call(t, admin, http.MethodPost, "/admin/card-secrets/batch", map[string]any{
				"product_id": f.product.ID, "sku_id": skuID, "secrets": []string{fmt.Sprintf("plain-card-%d", skuID)},
			})
		}
		require.Equal(t, 400, importCards(f.sku.ID).StatusCode)
		require.Zero(t, f.count(t, "card_secrets"))
		require.Zero(t, f.count(t, "card_secret_batches"))
		// 卡台导入与后台导入共用同一个入库检查。
		err := f.c.CardSecretRepo.CreateBatch([]cardsecretdomain.Secret{{ProductID: f.product.ID, SKUID: f.sku.ID, Secret: "zovo", Status: cardsecretdomain.StatusAvailable}})
		require.ErrorIs(t, err, cardsecretcontract.ErrAccountSKU)
		binding := map[string]any{"product_id": f.product.ID, "sku_id": f.sku.ID, "plan": "plus"}
		require.Equal(t, 400, f.call(t, admin, http.MethodPost, "/admin/zovocard/bindings", binding).StatusCode)

		// 关闭供货后，只要还有未售的号就继续独占。
		item := f.listed(t, admin, supplier, "acct1")
		specPath := fmt.Sprintf("/admin/supply/specs/%d", f.specID)
		enable := func(enabled bool) reply {
			return f.call(t, admin, http.MethodPut, specPath, map[string]any{"account_type_code": "claude", "enabled": enabled})
		}
		require.Equal(t, 0, enable(false).StatusCode)
		require.Equal(t, 400, importCards(f.sku.ID).StatusCode)

		// 卡密管理不能修改、删除、导出成品号行。
		card := f.card(t, item)
		ids := map[string]any{"ids": []uint{card.ID}}
		with := func(extra map[string]any) map[string]any {
			body := map[string]any{"ids": ids["ids"]}
			for key, value := range extra {
				body[key] = value
			}
			return body
		}
		for _, attempt := range []reply{
			f.call(t, admin, http.MethodPut, fmt.Sprintf("/admin/card-secrets/%d", card.ID), map[string]any{"secret": "tampered", "status": "available"}),
			f.call(t, admin, http.MethodPatch, "/admin/card-secrets/batch-status", with(map[string]any{"status": "available"})),
			f.call(t, admin, http.MethodPost, "/admin/card-secrets/batch-delete", ids),
			f.call(t, admin, http.MethodPost, "/admin/card-secrets/export", with(map[string]any{"format": "txt"})),
		} {
			require.Equal(t, 400, attempt.StatusCode, attempt.raw)
		}
		_, err = f.c.CardSecretService.ExportAvailableCardSecrets(cardsecretapp.ExportAvailableCardSecretInput{ProductID: f.product.ID, SKUID: f.sku.ID, Limit: 1, Format: "txt"})
		require.ErrorIs(t, err, cardsecretapp.ErrNotFound)
		_, err = f.c.CardSecretService.BatchDeleteCardSecrets(nil, 0, cardsecretapp.ListCardSecretInput{ProductID: f.product.ID})
		require.ErrorIs(t, err, cardsecretapp.ErrNotFound)
		require.EqualValues(t, 1, f.stock(t))

		require.Equal(t, 0, f.call(t, admin, http.MethodPost, itemPath("/admin/supply", item, "/delist"), map[string]any{"reason": "清空"}).StatusCode)
		require.Equal(t, 0, importCards(f.sku.ID).StatusCode)
		require.Equal(t, 400, enable(true).StatusCode, "已有普通卡密的 SKU 不能重新开放供货")

		other := productdomain.ProductSKU{ProductID: f.product.ID, SKUCode: "OTHER", SpecValuesJSON: jsonmap.JSON{"zh-CN": "普通"}, PriceAmount: f.sku.PriceAmount, IsActive: true}
		require.NoError(t, f.db.Create(&other).Error)
		open := func() reply {
			return f.call(t, admin, http.MethodPost, "/admin/supply/specs", map[string]any{"product_id": f.product.ID, "sku_id": other.ID, "account_type_code": "claude", "enabled": true})
		}
		require.Equal(t, 0, importCards(other.ID).StatusCode)
		require.Equal(t, 400, open().StatusCode)
		require.NoError(t, f.db.Exec("DELETE FROM card_secrets WHERE sku_id = ?", other.ID).Error)
		bound := zovocarddomain.Binding{ProductID: f.product.ID, SKUID: other.ID, Plan: "plus"}
		require.NoError(t, f.db.Create(&bound).Error)
		require.Equal(t, 400, open().StatusCode, "绑定了卡台补货的 SKU 不能开放供货")
		require.NoError(t, f.db.Delete(&bound).Error)
		require.Equal(t, 0, open().StatusCode)
	})
}

// 开放供货与导入普通卡密同时进行时只有一方成功。
func TestOpeningSupplyRacesWithCardImport(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		for round := range 8 {
			sku := productdomain.ProductSKU{ProductID: f.product.ID, SKUCode: fmt.Sprintf("RACE-%d", round), SpecValuesJSON: jsonmap.JSON{"zh-CN": "竞争"}, PriceAmount: f.sku.PriceAmount, IsActive: true}
			require.NoError(t, f.db.Create(&sku).Error)
			var opened, imported reply
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				opened = f.call(t, admin, http.MethodPost, "/admin/supply/specs", map[string]any{"product_id": f.product.ID, "sku_id": sku.ID, "account_type_code": "claude", "enabled": true})
			}()
			go func() {
				defer wg.Done()
				imported = f.call(t, admin, http.MethodPost, "/admin/card-secrets/batch", map[string]any{"product_id": f.product.ID, "sku_id": sku.ID, "secrets": []string{"plain"}})
			}()
			wg.Wait()
			require.NotEqual(t, opened.StatusCode == 0, imported.StatusCode == 0, "%s / %s", opened.raw, imported.raw)
		}
	})
}

func TestPurgeKeepsReviewRecordAndSoldAccounts(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		supplier := f.supplier(t, admin, "alpha")
		customer := f.member(t, "buyer@example.com")
		sold := f.listed(t, admin, supplier, "sold")
		order := f.placed(t, customer, 1)
		f.paid(t, order)
		f.deliver(t, order)

		rejected := f.submitted(t, supplier, "rejected")
		require.Equal(t, 0, f.call(t, admin, http.MethodPost, itemPath("/admin/supply", rejected, "/reject"), map[string]any{"revision": rejected["revision"], "reason": "凭证不清楚"}).StatusCode)
		withdrawn := f.submitted(t, supplier, "withdrawn")
		require.Equal(t, 0, f.call(t, supplier.token, http.MethodPost, itemPath("/supplier", withdrawn, "/withdraw"), nil).StatusCode)
		delisted := f.listed(t, admin, supplier, "delisted")
		require.Equal(t, 0, f.call(t, admin, http.MethodPost, itemPath("/admin/supply", delisted, "/delist"), map[string]any{"reason": "下架"}).StatusCode)
		pending, onSale := f.submitted(t, supplier, "pending"), f.listed(t, admin, supplier, "onsale")
		recent := f.submitted(t, supplier, "recent")
		require.Equal(t, 0, f.call(t, supplier.token, http.MethodPost, itemPath("/supplier", recent, "/withdraw"), nil).StatusCode)

		_, purged := f.maintain(t)
		require.Zero(t, purged, "未满 30 天不清除")
		age := func(item map[string]any, count int) {
			require.NoError(t, f.db.Exec("UPDATE account_items SET closed_at = ?, created_at = ?, updated_at = ? WHERE id = ?", days(-count), days(-count), days(-count), item["id"]).Error)
		}
		for _, item := range []map[string]any{sold, rejected, withdrawn, delisted, pending, onSale} {
			age(item, 31)
		}
		age(recent, 29)
		_, purged = f.maintain(t)
		require.Equal(t, 3, purged)

		for _, item := range []map[string]any{rejected, withdrawn, delisted} {
			row := f.itemRow(t, item)
			require.Empty(t, row.CredentialCipher)
			require.NotNil(t, row.PurgedAt)
			require.NotEmpty(t, row.PrimaryEmailHash)
			proof := fmt.Sprintf("/admin/supply/payment-proofs/%d", row.PaymentProofID)
			require.Equal(t, http.StatusNotFound, f.call(t, admin, http.MethodGet, proof, nil).http.Code)
			require.Equal(t, 400, f.call(t, admin, http.MethodPost, itemPath("/admin/supply", item, "/reveal"), map[string]any{"reason": "核对"}).StatusCode)
		}
		require.Equal(t, "凭证不清楚", f.itemRow(t, rejected).StatusReason)
		for _, item := range []map[string]any{sold, pending, onSale, recent} {
			require.NotEmpty(t, f.itemRow(t, item).CredentialCipher)
		}
		require.Contains(t, f.accounts(customer, order).raw, "sold-Secret-Pa55")
		require.EqualValues(t, 4, f.count(t, "supply_payment_proofs"))

		// 清除后仍能识别历史，也能重新提交并重新计时。
		again := f.submitted(t, supplier, "rejected")
		detail := f.call(t, admin, http.MethodGet, itemPath("/admin/supply", again, ""), nil).ok(t)
		require.Len(t, detail["history"], 1)
	})
}

func TestUpgradeBackfillsClosedTimeAndDelistDays(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		supplier := f.supplier(t, admin, "alpha")
		rejected := f.submitted(t, supplier, "rejected")
		require.Equal(t, 0, f.call(t, admin, http.MethodPost, itemPath("/admin/supply", rejected, "/reject"), map[string]any{"revision": rejected["revision"], "reason": "不合格"}).StatusCode)
		require.NoError(t, f.db.Exec("UPDATE account_items SET closed_at = NULL").Error)
		require.NoError(t, f.db.Exec("UPDATE supply_specs SET delist_days = NULL").Error)

		require.NoError(t, f.migrate())
		row := f.itemRow(t, rejected)
		require.WithinDuration(t, *row.ReviewedAt, *row.ClosedAt, time.Millisecond)
		specs := f.call(t, admin, http.MethodGet, "/admin/supply/specs", nil).list(t)
		require.EqualValues(t, supplydomain.DefaultDelistDays, specs[0]["delist_days"])
	})
}

func TestMaintenanceClosesAccountsWhoseStockWasRemoved(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		item := f.listed(t, admin, f.supplier(t, admin, "alpha"), "acct1")
		require.NoError(t, f.c.CardSecretRepo.DeleteByProduct(f.product.ID))
		f.maintain(t)
		require.Equal(t, "delisted", f.itemRow(t, item).Status)
		require.Zero(t, f.count(t, "account_claims"))
	})
}
