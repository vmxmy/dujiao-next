package integrationtest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dujiao-next/internal/constants"
	apicredentialdomain "github.com/dujiao-next/internal/modules/apicredential/domain"
	cardsecretdomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	fulfillmentapp "github.com/dujiao-next/internal/modules/fulfillment/application"
	fulfillmentdomain "github.com/dujiao-next/internal/modules/fulfillment/domain"
	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"
	resellerdomain "github.com/dujiao-next/internal/modules/reseller/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/upstream"

	"github.com/stretchr/testify/require"
)

// requireNoCredentials 确认文本里没有某个号的任何凭据，也没有把内部引用当作交付内容。
func requireNoCredentials(t *testing.T, text, name, where string) {
	t.Helper()
	require.NotContains(t, text, "account-item:", where)
	for key, secret := range credentials(name) {
		if !strings.HasSuffix(key, "expires_at") {
			require.NotContains(t, text, secret, "%s: %s", where, key)
		}
	}
}

func TestOnlyTheBuyerReadsDeliveredAccounts(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		supplier := f.supplier(t, admin, "alpha")
		member, visitor := f.member(t, "buyer@example.com"), guest("guest@example.com")
		for _, name := range []string{"acct1", "acct2", "acct3"} {
			f.listed(t, admin, supplier, name)
		}

		order := f.placed(t, member, 2)
		require.Equal(t, 404, f.accounts(member, order).StatusCode, "付款交付之前没有凭据")
		callback := f.payment(t, order)
		for range 2 {
			_, err := f.c.PaymentService.HandleCallback(callback)
			require.NoError(t, err)
		}
		f.deliver(t, order)
		_, err := f.c.FulfillmentService.CreateAuto(order.Children[0].ID)
		require.ErrorIs(t, err, fulfillmentapp.ErrOrderStatusInvalid, "重复交付任务不能再取一个号")
		require.EqualValues(t, 1, f.stock(t))

		read := f.accounts(member, order)
		require.Contains(t, read.http.Header().Get("Cache-Control"), "no-store")
		groups := read.list(t)
		require.Len(t, groups, 1)
		require.Equal(t, order.Children[0].OrderNo, groups[0]["order_no"])
		accounts := groups[0]["accounts"].([]any)
		require.Len(t, accounts, 2, "一单多个号分开返回")
		for i, account := range accounts {
			want := credentials(fmt.Sprintf("acct%d", i+1))
			got := map[string]string{}
			for _, raw := range account.(map[string]any)["fields"].([]any) {
				field := raw.(map[string]any)
				got[field["key"].(string)] = field["value"].(string)
				require.Equal(t, field["key"] == "primary_email_password" || field["key"] == "proxy", field["sensitive"], field["key"])
				require.Len(t, field["labels"], 3)
			}
			require.Equal(t, want, got)
		}

		visited := f.placed(t, visitor, 1)
		f.paid(t, visited)
		f.deliver(t, visited)
		require.Contains(t, f.accounts(visitor, visited).raw, "acct3-Secret-Pa55")

		stranger, wrongPassword := f.member(t, "other@example.com"), guest("guest@example.com")
		wrongPassword.password = "wrong-Pa55"
		for name, denied := range map[string]reply{
			"另一个用户":     f.accounts(stranger, order),
			"用户读游客订单":   f.accounts(stranger, visited),
			"密码错误的游客":   f.accounts(wrongPassword, visited),
			"换邮箱的游客":    f.accounts(guest("another@example.com"), visited),
			"游客读用户订单":   f.accounts(visitor, order),
			"供应商读买家订单":  f.accounts(buyer{token: supplier.token}, order),
			"未登录":       f.accounts(buyer{token: "invalid"}, order),
			"子订单也要校验归属": f.accounts(stranger, &order.Children[0]),
		} {
			require.NotEqual(t, 0, denied.StatusCode, name)
			require.NotContains(t, denied.raw, "Secret-Pa55", name)
		}
	})
}

func TestCredentialsAppearNowhereElse(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		supplier := f.supplier(t, admin, "alpha")
		member := f.member(t, "buyer@example.com")
		item := f.listed(t, admin, supplier, "acct1")
		order := f.placed(t, member, 1)
		f.paid(t, order)
		f.deliver(t, order)
		child := order.Children[0]

		var fulfillment fulfillmentdomain.Fulfillment
		require.NoError(t, f.db.Where("order_id = ?", child.ID).First(&fulfillment).Error)
		require.Empty(t, fulfillment.Payload)
		require.Equal(t, []uint{f.card(t, item).ID}, fulfillment.AccountRefs)

		orderPath := "/orders/" + order.OrderNo
		outlets := map[string]reply{
			"买家订单详情":   f.as(member, http.MethodGet, orderPath, nil),
			"买家订单列表":   f.as(member, http.MethodGet, "/orders", nil),
			"买家下载交付内容": f.as(member, http.MethodGet, orderPath+"/fulfillment/download", nil),
			"后台订单列表":   f.call(t, admin, http.MethodGet, "/admin/orders", nil),
			"后台订单详情":   f.call(t, admin, http.MethodGet, fmt.Sprintf("/admin/orders/%d", order.ID), nil),
			"后台下载交付内容": f.call(t, admin, http.MethodGet, fmt.Sprintf("/admin/orders/%d/fulfillment/download", order.ID), nil),
			"后台成品号详情":  f.call(t, admin, http.MethodGet, itemPath("/admin/supply", item, ""), nil),
			"供应商成品号":   f.call(t, supplier.token, http.MethodGet, itemPath("/supplier", item, ""), nil),
			"供应商成品号列表": f.call(t, supplier.token, http.MethodGet, "/supplier/items?sale_status=sold", nil),
		}
		for where, outlet := range outlets {
			requireNoCredentials(t, outlet.raw, "acct1", where)
		}
		require.Contains(t, outlets["后台订单详情"].raw, "a******@example.com")
		require.Contains(t, outlets["买家订单详情"].raw, `"account_count":1`)
		require.Equal(t, 400, outlets["买家下载交付内容"].StatusCode)

		// 供应商只看到售出状态。
		sold := outlets["供应商成品号列表"].list(t)
		require.Len(t, sold, 1)
		require.Equal(t, "sold", sold[0]["sale_status"])
		requireNoSalePrice(t, outlets["供应商成品号列表"].raw)
		for _, private := range []string{order.OrderNo, child.OrderNo, "buyer@example.com", "order_id", "card_secret"} {
			require.NotContains(t, outlets["供应商成品号列表"].raw, private)
		}

		// 卡密列表只显示引用，人工交付不能写入成品号订单。
		cards := f.call(t, admin, http.MethodGet, "/admin/card-secrets?product_id="+fmt.Sprint(f.product.ID), nil).list(t)
		require.Equal(t, "account", cards[0]["kind"])
		require.NotContains(t, fmt.Sprint(cards), "Secret-Pa55")
		f.listed(t, admin, supplier, "acct2")
		waiting := f.placed(t, member, 1)
		f.paid(t, waiting)
		require.Equal(t, 400, f.call(t, admin, http.MethodPost, "/admin/fulfillments", map[string]any{"order_id": waiting.Children[0].ID, "payload": "手工填写"}).StatusCode)

		tables, err := f.db.Migrator().GetTables()
		require.NoError(t, err)
		for _, table := range tables {
			var rows []map[string]any
			require.NoError(t, f.db.Table(table).Find(&rows).Error)
			dump := fmt.Sprintf("%s", rows)
			require.NotContains(t, dump, "acct1-Secret-Pa55", table)
			require.NotContains(t, dump, "acct1-login@example.com", table)
		}
	})
}

func TestUnreadableCredentialsAreNeverDelivered(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		supplier := f.supplier(t, admin, "alpha")
		member := f.member(t, "buyer@example.com")
		item := f.listed(t, admin, supplier, "acct1")
		order := f.placed(t, member, 1)
		f.paid(t, order)
		original := f.itemRow(t, item).CredentialCipher
		damage := func(cipher string) {
			require.NoError(t, f.db.Exec("UPDATE account_items SET credential_cipher = ? WHERE id = ?", cipher, item["id"]).Error)
		}
		for _, broken := range []string{"", "not-a-cipher"} {
			damage(broken)
			_, err := f.c.FulfillmentService.CreateAuto(order.Children[0].ID)
			require.ErrorIs(t, err, fulfillmentapp.ErrCredentialsUnavailable)
			require.Zero(t, f.count(t, "fulfillments"))
			require.Equal(t, cardsecretdomain.StatusReserved, f.card(t, item).Status)
			require.Equal(t, constants.OrderStatusPaid, f.loadOrder(t, order.OrderNo).Children[0].Status)
		}
		damage(original)
		f.deliver(t, order)
		damage("not-a-cipher")
		failed := f.accounts(member, order)
		require.Equal(t, 500, failed.StatusCode)
		requireNoCredentials(t, failed.raw, "acct1", "解密失败")
	})
}

func TestRefundBeforeDeliveryReturnsAccountToSale(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		supplier := f.supplier(t, admin, "alpha")
		member, visitor := f.member(t, "buyer@example.com"), guest("guest@example.com")
		item := f.listed(t, admin, supplier, "acct1")
		refund := func(orderID uint, action, amount string) reply {
			return f.call(t, admin, http.MethodPost, fmt.Sprintf("/admin/orders/%d/%s", orderID, action), map[string]any{"amount": amount, "remark": "退款"})
		}

		order := f.placed(t, member, 1)
		f.paid(t, order)
		require.Equal(t, 0, refund(order.ID, "refund-to-wallet", "100").StatusCode)
		require.Zero(t, f.stock(t), "部分退款不放回")
		require.Equal(t, 0, refund(order.ID, "refund-to-wallet", "677").StatusCode)
		require.EqualValues(t, 1, f.stock(t), "全额退款后回到可售")
		require.Equal(t, "on_sale", f.supplierItem(t, supplier, item)["sale_status"])
		_, err := f.c.FulfillmentService.CreateAuto(order.Children[0].ID)
		require.ErrorIs(t, err, fulfillmentapp.ErrOrderStatusInvalid)

		// 游客线下退款，按子订单退。占用期间已要求下架，退款后直接下架。
		order = f.placed(t, visitor, 1)
		f.paid(t, order)
		require.EqualValues(t, 1, f.call(t, admin, http.MethodPost, itemPath("/admin/supply", item, "/delist"), map[string]any{"reason": "下架"}).ok(t)["pending"])
		require.Equal(t, 0, refund(order.Children[0].ID, "manual-refund", "777").StatusCode)
		require.Zero(t, f.stock(t))
		require.Equal(t, "delisted", f.itemRow(t, item).Status)

		// 交付之后，父订单与子订单的原有退款入口都被拦截，并指引到售后。
		sold := f.listed(t, admin, supplier, "acct2")
		order = f.placed(t, member, 1)
		f.paid(t, order)
		f.deliver(t, order)
		for _, blocked := range []reply{
			refund(order.ID, "refund-to-wallet", "777"), refund(order.Children[0].ID, "refund-to-wallet", "1"),
			refund(order.ID, "manual-refund", "777"), refund(order.Children[0].ID, "manual-refund", "1"),
			f.call(t, admin, http.MethodPatch, fmt.Sprintf("/admin/orders/%d", order.ID), map[string]any{"status": "refunded"}),
			f.call(t, admin, http.MethodPatch, fmt.Sprintf("/admin/orders/%d", order.Children[0].ID), map[string]any{"status": "partially_refunded"}),
		} {
			require.Equal(t, 400, blocked.StatusCode, blocked.raw)
			require.Contains(t, blocked.Msg, "成品号售后")
		}
		require.Zero(t, f.stock(t))
		require.Equal(t, "sold", f.supplierItem(t, supplier, sold)["sale_status"])
	})
}

// 普通卡密订单的行为不变：交付内容照旧写入交付记录；退款也不自动放回（既有行为，不在本次范围）。
func TestPlainCardOrdersKeepTheirBehaviour(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		member := f.member(t, "buyer@example.com")
		plain := productdomain.ProductSKU{ProductID: f.product.ID, SKUCode: "PLAIN", SpecValuesJSON: jsonmap.JSON{"zh-CN": "普通"}, PriceAmount: f.sku.PriceAmount, IsActive: true}
		require.NoError(t, f.db.Create(&plain).Error)
		require.Equal(t, 0, f.call(t, admin, http.MethodPost, "/admin/card-secrets/batch", map[string]any{
			"product_id": f.product.ID, "sku_id": plain.ID, "secrets": []string{"CARD-1", "CARD-2"},
		}).StatusCode)

		created := f.order(member, plain.ID, 1).ok(t)
		require.Equal(t, false, created["items"].([]any)[0].(map[string]any)["is_account"])
		order := f.loadOrder(t, created["order_no"].(string))
		f.paid(t, order)
		f.deliver(t, order)
		detail := f.as(member, http.MethodGet, "/orders/"+order.OrderNo, nil)
		require.Contains(t, detail.raw, `"payload":"CARD-1"`)
		require.Equal(t, "CARD-1", f.as(member, http.MethodGet, "/orders/"+order.OrderNo+"/fulfillment/download", nil).raw)
		require.Equal(t, 404, f.accounts(member, order).StatusCode)

		canceled := f.loadOrder(t, f.order(member, plain.ID, 1).ok(t)["order_no"].(string))
		f.expire(t, canceled)
		available, err := f.c.CardSecretRepo.CountAvailable(f.product.ID, plain.ID)
		require.NoError(t, err)
		require.EqualValues(t, 1, available)
	})
}

// 迟到付款恢复订单时只能取成品号；号已被别人买走就按库存不足处理。
func TestLatePaymentNeverSellsTheSameAccountTwice(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		f.listed(t, admin, f.supplier(t, admin, "alpha"), "acct1")
		first, second := f.member(t, "first@example.com"), f.member(t, "second@example.com")

		late := f.placed(t, first, 1)
		callback := f.payment(t, late)
		f.expire(t, late)
		winner := f.placed(t, second, 1)
		f.paid(t, winner)
		f.deliver(t, winner)

		_, err := f.c.PaymentService.HandleCallback(callback)
		require.NoError(t, err)
		require.Equal(t, constants.OrderStatusCanceled, f.loadOrder(t, late.OrderNo).Status)
		confirm := f.call(t, admin, http.MethodPost, fmt.Sprintf("/admin/orders/%d/manual-confirm-payment", late.ID), map[string]any{"payment_id": callback.PaymentID, "remark": "核实到账"})
		require.NotEqual(t, 0, confirm.StatusCode, confirm.raw)
		require.Equal(t, constants.OrderStatusCanceled, f.loadOrder(t, late.OrderNo).Status)
		require.NotContains(t, f.accounts(first, late).raw, "Secret-Pa55")
		require.Contains(t, f.accounts(second, winner).raw, "acct1-Secret-Pa55")
		var used int64
		require.NoError(t, f.db.Model(&cardsecretdomain.Secret{}).Where("status = ?", cardsecretdomain.StatusUsed).Count(&used).Error)
		require.EqualValues(t, 1, used)
	})
}

func TestOtherChannelsNeitherShowNorSellAccounts(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		supplier := f.supplier(t, admin, "alpha")
		f.listed(t, admin, supplier, "acct1")
		member := f.member(t, "buyer@example.com")
		require.EqualValues(t, 1, f.stock(t))

		var owner userdomain.User
		require.NoError(t, f.db.Where("email = ?", "buyer@example.com").First(&owner).Error)
		require.NoError(t, f.db.Create(&apicredentialdomain.ApiCredential{
			UserID: owner.ID, ApiKey: "fixture-key", ApiSecret: "fixture-secret", Status: constants.ApiCredentialStatusApproved, IsActive: true,
		}).Error)
		channel, err := f.c.ChannelClientService.CreateChannelClient("bot", "telegram_bot", "", "", "")
		require.NoError(t, err)
		profile := resellerdomain.Profile{UserID: owner.ID, Status: resellerdomain.ProfileStatusActive, SettlementStatus: "normal"}
		require.NoError(t, f.db.Create(&profile).Error)
		now := time.Now()
		require.NoError(t, f.db.Create(&resellerdomain.Domain{
			ResellerID: profile.ID, Domain: "shop.example.test", Type: resellerdomain.DomainTypeCustom, VerifiedAt: &now,
			VerificationStatus: resellerdomain.DomainVerificationVerified, Status: resellerdomain.DomainStatusActive, IsPrimary: true,
		}).Error)

		signed := func(prefix, key, secret, method, path string, body any) reply {
			payload := []byte{}
			if body != nil {
				payload, _ = json.Marshal(body)
			}
			request := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(string(payload)))
			timestamp := time.Now().Unix()
			signature := upstream.Sign(secret, method, request.URL.Path, timestamp, payload)
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set(prefix+"-Timestamp", fmt.Sprint(timestamp))
			request.Header.Set(prefix+"-Signature", signature)
			if prefix == "Dujiao-Next-Channel" {
				request.Header.Set(prefix+"-Key", key)
			} else {
				request.Header.Set(upstream.HeaderApiKey, key)
			}
			return f.do(request)
		}
		downstream := func(method, path string, body any) reply {
			return signed("Dujiao-Next", "fixture-key", "fixture-secret", method, "/upstream"+path, body)
		}
		bot := func(method, path string, body any) reply {
			return signed("Dujiao-Next-Channel", channel.ChannelKey, channel.ChannelSecret, method, "/channel"+path, body)
		}
		shop := func(method, path string, body any) reply {
			payload, _ := json.Marshal(body)
			request := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(string(payload)))
			request.Host = "shop.example.test"
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Authorization", "Bearer "+member.token)
			return f.do(request)
		}
		item := map[string]any{"product_id": f.product.ID, "sku_id": f.sku.ID, "quantity": 1}
		productID := fmt.Sprint(f.product.ID)
		orders := f.count(t, "orders")
		check := func(accountVisible bool) {
			for name, listing := range map[string]reply{
				"分销列表": shop(http.MethodGet, "/public/products", nil), "分销详情": shop(http.MethodGet, "/public/products/claude-account", nil),
				"下游列表": downstream(http.MethodGet, "/products", nil), "下游含下架列表": downstream(http.MethodGet, "/products?include_inactive=true", nil),
				"下游详情": downstream(http.MethodGet, "/products/"+productID, nil),
				"渠道列表": bot(http.MethodGet, "/catalog/products", nil), "渠道详情": bot(http.MethodGet, "/catalog/products/"+productID, nil),
			} {
				require.Less(t, listing.http.Code, 500, name)
				require.Equal(t, accountVisible, strings.Contains(listing.raw, "Claude 成品号"), "%s: %s", name, listing.raw)
				require.NotContains(t, listing.raw, "Pro 月付", name)
			}
			for name, sale := range map[string]reply{
				"分销预览": shop(http.MethodPost, "/orders/preview", map[string]any{"items": []any{item}}),
				"分销下单": shop(http.MethodPost, "/orders", map[string]any{"items": []any{item}}),
				"下游下单": downstream(http.MethodPost, "/orders", map[string]any{"sku_id": f.sku.ID, "quantity": 1, "downstream_order_no": ""}),
				"渠道预览": bot(http.MethodPost, "/orders/preview", map[string]any{"channel_user_id": "42", "items": []any{item}}),
				"渠道下单": bot(http.MethodPost, "/orders", map[string]any{"channel_user_id": "42", "items": []any{item}}),
			} {
				require.NotContains(t, sale.raw, `"order_no"`, name)
				require.GreaterOrEqual(t, sale.http.Code+sale.StatusCode, 400, "%s: %s", name, sale.raw)
				require.NotContains(t, sale.raw, "unauthorized", name)
			}
			require.Equal(t, orders, f.count(t, "orders"))
			require.EqualValues(t, 1, f.stock(t))
		}
		check(false)

		// 同一商品还有普通 SKU 时，其他渠道只看到普通 SKU 及其库存。
		plain := productdomain.ProductSKU{ProductID: f.product.ID, SKUCode: "PLAIN", SpecValuesJSON: jsonmap.JSON{"zh-CN": "普通规格"}, PriceAmount: f.sku.PriceAmount, IsActive: true}
		require.NoError(t, f.db.Create(&plain).Error)
		require.Equal(t, 0, f.call(t, admin, http.MethodPost, "/admin/card-secrets/batch", map[string]any{
			"product_id": f.product.ID, "sku_id": plain.ID, "secrets": []string{"CARD-1", "CARD-2"},
		}).StatusCode)
		check(true)
		require.EqualValues(t, 2, shop(http.MethodGet, "/public/products/claude-account", nil).ok(t)["auto_stock_available"])
		require.EqualValues(t, 3, f.call(t, "", http.MethodGet, "/public/products/claude-account", nil).ok(t)["auto_stock_available"])
		require.Contains(t, downstream(http.MethodPost, "/orders", map[string]any{"sku_id": plain.ID, "quantity": 1}).raw, `"order_no"`)
	})
}
