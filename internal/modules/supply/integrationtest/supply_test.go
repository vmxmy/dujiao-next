package integrationtest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	cardsecretdomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
	supplyapp "github.com/dujiao-next/internal/modules/supply/application"
	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
	supplystore "github.com/dujiao-next/internal/modules/supply/infrastructure/gormstore"

	"github.com/stretchr/testify/require"
)

func TestSupplierOnlySeesOwnData(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		alpha, beta := f.supplier(t, admin, "alpha"), f.supplier(t, admin, "beta")
		item := f.submitted(t, alpha, "acct1")

		for _, attempt := range []struct{ method, action string }{
			{http.MethodGet, ""}, {http.MethodPut, ""}, {http.MethodPost, "/withdraw"}, {http.MethodPost, "/delist-request"},
		} {
			result := f.call(t, beta.token, attempt.method, itemPath("/supplier", item, attempt.action),
				map[string]any{"revision": 1, "supply_price": "1", "reason": "x", "supplier_id": alpha.id})
			require.Equal(t, 404, result.StatusCode, "%s %s: %s", attempt.method, attempt.action, result.raw)
		}
		foreign := fmt.Sprintf("supplier_id=%d&batch_id=%.0f", alpha.id, item["batch_id"])
		require.Empty(t, f.call(t, beta.token, http.MethodGet, "/supplier/items?"+foreign, nil).list(t))
		require.Empty(t, f.call(t, beta.token, http.MethodGet, "/supplier/batches?"+foreign, nil).list(t))

		proofPath := fmt.Sprintf("/supplier/payment-proofs/%.0f", item["payment_proof_id"])
		require.Equal(t, http.StatusNotFound, f.call(t, beta.token, http.MethodGet, proofPath, nil).http.Code)
		own := f.call(t, alpha.token, http.MethodGet, proofPath, nil)
		require.Equal(t, "image/png", own.http.Header().Get("Content-Type"))
		require.Contains(t, own.raw, proofMarker)

		// 别人的付款凭证不能拿来提交。
		_, rowErrors := f.call(t, beta.token, http.MethodPost, "/supplier/batches",
			f.submitBody(f.proof(t, alpha.token, "/supplier"), credentials("acct2"))).submitted(t)
		require.Equal(t, "proof_invalid", rowErrors[0].Code)

		outsider := f.user(t, "buyer@example.com")
		require.Equal(t, 403, f.call(t, outsider, http.MethodGet, "/supplier/profile", nil).StatusCode)
		for _, path := range []string{"/supplier/specs", "/supplier/items", "/supplier/batches", itemPath("/supplier", item, "")} {
			body := f.call(t, alpha.token, http.MethodGet, path, nil).raw
			requireNoSalePrice(t, body)
			for _, hidden := range []string{"INTERNAL-CODE", "price_amount", "supplier_name", "reviewed_by"} {
				require.NotContains(t, body, hidden, path)
			}
		}
	})
}

func TestSalePriceCheckReadsFieldsInsteadOfText(t *testing.T) {
	requireNoSalePrice(t, `{"data":[{"created_at":"2026-12-23T10:49:08.309777123Z","supply_price":"12.50","id":3}]}`)
	for _, leaking := range []string{
		`{"data":[{"supply_price":"777.00"}]}`, `{"data":{"nested":[{"amount":777}]}}`, `{"data":{"unit_price":"1.00"}}`,
	} {
		var body any
		require.NoError(t, json.Unmarshal([]byte(leaking), &body))
		require.NotEmpty(t, salePriceFields("", body), leaking)
	}
}

func TestDuplicateSubmissions(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		alpha, beta := f.supplier(t, admin, "alpha"), f.supplier(t, admin, "beta")

		const attempts = 8
		bodies := make([]map[string]any, attempts)
		for i := range bodies {
			owner := []supplierLogin{alpha, beta}[i%2]
			bodies[i] = f.submitBody(f.proof(t, owner.token, "/supplier"), credentials("race"))
		}
		replies := make([]reply, attempts)
		var wait sync.WaitGroup
		for i := range bodies {
			wait.Go(func() {
				replies[i] = f.call(t, []supplierLogin{alpha, beta}[i%2].token, http.MethodPost, "/supplier/batches", bodies[i])
			})
		}
		wait.Wait()
		accepted := 0
		for _, result := range replies {
			batchID, rowErrors := result.submitted(t)
			if batchID > 0 {
				accepted++
				continue
			}
			require.Len(t, rowErrors, 2)
			require.Equal(t, "duplicate", rowErrors[0].Code)
			require.Equal(t, "重复", rowErrors[0].Message)
		}
		require.Equal(t, 1, accepted)
		require.EqualValues(t, 1, f.count(t, "account_items"))
		require.EqualValues(t, 1, f.count(t, "supply_batches"))

		// 主邮箱统一大小写与空格后全库唯一；换一个登录账号也不行。
		variant := credentials("other")
		variant["primary_email"] = "  RACE-Mail@Example.com "
		submitVariant := func() (uint, []rowError) {
			return f.call(t, beta.token, http.MethodPost, "/supplier/batches",
				f.submitBody(f.proof(t, beta.token, "/supplier"), variant)).submitted(t)
		}
		_, rowErrors := submitVariant()
		require.Equal(t, []rowError{{Row: 1, Field: "primary_email", Code: "duplicate", Message: "重复"}}, rowErrors)

		// 驳回后释放占用，审核下一个号时能看到这条历史。
		winner := f.call(t, admin, http.MethodGet, "/admin/supply/items", nil).list(t)[0]
		f.call(t, admin, http.MethodPost, itemPath("/admin/supply", winner, "/reject"),
			map[string]any{"revision": winner["revision"], "reason": "凭证看不清"})
		_, rowErrors = submitVariant()
		require.Empty(t, rowErrors)
		next := f.call(t, admin, http.MethodGet, "/admin/supply/items?status=pending", nil).list(t)[0]
		history := f.call(t, admin, http.MethodGet, itemPath("/admin/supply", next, ""), nil).ok(t)["history"].([]any)
		require.Len(t, history, 1)
		require.Equal(t, "凭证看不清", history[0].(map[string]any)["status_reason"])
	})
}

// 预检查之间有时间差，最终由数据库唯一约束兜底；这里绕过预检查直接并发写占用。
func TestConcurrentClaimsAreUniqueInDatabase(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		store := supplystore.New(f.db)
		results := make([]error, 16)
		var wait sync.WaitGroup
		for i := range results {
			wait.Go(func() {
				results[i] = store.CreateClaims([]supplydomain.Claim{{Kind: supplydomain.ClaimKindEmail, Hash: "same", ItemID: uint(i + 1)}})
			})
		}
		wait.Wait()
		accepted := 0
		for _, err := range results {
			if err == nil {
				accepted++
				continue
			}
			require.ErrorIs(t, err, supplycontract.ErrDuplicate)
		}
		require.Equal(t, 1, accepted)
	})
}

func TestRevealNeedsPermissionAndReasonAndLeavesLog(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		root := f.superAdmin(t, "admin")
		item := f.submitted(t, f.supplier(t, root, "alpha"), "acct1")
		reveal := itemPath("/admin/supply", item, "/reveal")
		operator := f.admin(t, "operator", false, "operations")
		viewer := f.admin(t, "viewer", false, "credential_viewer")
		withReason := map[string]any{"reason": "买家报障核对"}

		denied := f.call(t, operator, http.MethodPost, reveal, withReason)
		require.NotEqual(t, 0, denied.StatusCode)
		for _, token := range []string{viewer, root} {
			blank := f.call(t, token, http.MethodPost, reveal, map[string]any{"reason": "  "})
			require.Equal(t, 400, blank.StatusCode)
			require.NotContains(t, denied.raw+blank.raw, "acct1-Secret-Pa55")
		}
		require.Zero(t, f.count(t, "credential_access_logs"))

		for _, token := range []string{viewer, root} {
			values := f.call(t, token, http.MethodPost, reveal, withReason).ok(t)["values"].(map[string]any)
			require.Equal(t, "acct1-Secret-Pa55", values["primary_email_password"])
		}
		logs := f.call(t, root, http.MethodGet, "/admin/supply/access-logs", nil).list(t)
		require.Len(t, logs, 2)
		require.Equal(t, "admin", logs[0]["admin_username"])
		require.Equal(t, "viewer", logs[1]["admin_username"])
		require.Equal(t, "买家报障核对", logs[1]["reason"])

		// 运营能审核，但列表与详情只有打码内容。
		for _, path := range []string{"/admin/supply/items", itemPath("/admin/supply", item, "")} {
			body := f.call(t, operator, http.MethodGet, path, nil)
			require.Equal(t, 0, body.StatusCode)
			for key, secret := range credentials("acct1") {
				if !strings.HasSuffix(key, "expires_at") {
					require.NotContains(t, body.raw, secret, path)
				}
			}
		}
	})
}

func TestWildcardRolesCannotRevealOrReadProofs(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		root := f.superAdmin(t, "admin")
		item := f.submitted(t, f.supplier(t, root, "alpha"), "acct1")
		reveal := itemPath("/admin/supply", item, "/reveal")
		proof := fmt.Sprintf("/admin/supply/payment-proofs/%.0f", item["payment_proof_id"])
		reason := map[string]any{"reason": "核对"}
		canReveal := func(token string) bool {
			body := f.call(t, token, http.MethodPost, reveal, reason)
			require.Equal(t, body.StatusCode == 0, strings.Contains(body.raw, "acct1-Secret-Pa55"), body.raw)
			return body.StatusCode == 0
		}
		canReadProof := func(token string) bool {
			return strings.Contains(f.call(t, token, http.MethodGet, proof, nil).raw, proofMarker)
		}

		for i, policy := range [][2]string{
			{"/admin/*", "*"}, {"/*", "*"}, {"/admin/supply/*", "*"},
			{"/admin/supply/items/*", "POST"}, {"/admin/supply/items/:id/:action", "POST"}, {"/admin/supply/payment-proofs/*", "GET"},
		} {
			role := fmt.Sprintf("wildcard_%d", i)
			require.NoError(t, f.c.AuthzService.GrantRolePolicy(role, policy[0], policy[1]))
			token := f.admin(t, role, false, role)
			require.False(t, canReveal(token), policy)
			require.False(t, canReadProof(token), policy)
			if i == 0 {
				// 通配角色的其他权限不受影响。
				require.Equal(t, 0, f.call(t, token, http.MethodGet, itemPath("/admin/supply", item, ""), nil).StatusCode)
			}
		}
		require.Zero(t, f.count(t, "credential_access_logs"))

		require.NoError(t, f.c.AuthzService.GrantRolePolicy("exact_reveal", "/admin/supply/items/:id/reveal", "POST"))
		require.NoError(t, f.c.AuthzService.GrantRolePolicy("exact_proof", "/admin/supply/payment-proofs/:id", "GET"))
		for _, access := range []struct {
			role          string
			reveal, proof bool
		}{
			{"readonly_auditor", false, false}, {"operations", false, false}, {"credential_viewer", true, false}, {"supply_proof_viewer", false, true},
			{"support", false, false}, {"integration", false, false}, {"finance", false, false}, {"system_admin", false, false},
			{"exact_reveal", true, false}, {"exact_proof", false, true},
		} {
			token := f.admin(t, access.role, false, access.role)
			require.Equal(t, access.reveal, canReveal(token), access.role)
			require.Equal(t, access.proof, canReadProof(token), access.role)
		}
		require.EqualValues(t, 2, f.count(t, "credential_access_logs"))
	})
}

func TestApprovalListsOneSellableReference(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		supplier := f.supplier(t, admin, "alpha")
		item := f.submitted(t, supplier, "acct1")
		approve := itemPath("/admin/supply", item, "/approve")

		incomplete := approval(item)
		incomplete["handover_checks"] = []string{"primary_email"}
		otherPrice := approval(item)
		otherPrice["supply_price"] = "1"
		for _, body := range []map[string]any{incomplete, otherPrice} {
			require.Equal(t, 400, f.call(t, admin, http.MethodPost, approve, body).StatusCode)
		}
		// 审核期间供应商改过内容，旧版本不能通过。
		edited := f.call(t, supplier.token, http.MethodPut, itemPath("/supplier", item, ""),
			map[string]any{"revision": item["revision"], "supply_price": "12.50", "values": map[string]string{"primary_email_password": "changed-Pa55"}})
		require.Equal(t, 0, edited.StatusCode, edited.raw)
		require.Equal(t, 400, f.call(t, admin, http.MethodPost, approve, approval(item)).StatusCode)

		current := f.call(t, supplier.token, http.MethodGet, itemPath("/supplier", item, ""), nil).ok(t)
		approved := f.call(t, admin, http.MethodPost, approve, approval(current))
		require.Equal(t, 0, approved.StatusCode, approved.raw)

		require.Equal(t, 400, f.call(t, admin, http.MethodPost, approve, approval(current)).StatusCode, "重复通过不能再生成一行库存")

		var cards []cardsecretdomain.Secret
		require.NoError(t, f.db.Find(&cards).Error)
		require.Len(t, cards, 1)
		require.Equal(t, cardsecretdomain.KindAccount, cards[0].Kind)
		require.Equal(t, fmt.Sprintf("account-item:%.0f", item["id"]), cards[0].Secret)
		require.Zero(t, f.count(t, "card_secret_batches"))
		public := f.call(t, "", http.MethodGet, "/public/products/claude-account", nil).ok(t)
		require.EqualValues(t, 1, public["auto_stock_available"])
		require.Equal(t, true, public["skus"].([]any)[0].(map[string]any)["is_account"])

		// 通过后供应商不能再改或撤，只能申请下架。
		current = f.call(t, supplier.token, http.MethodGet, itemPath("/supplier", item, ""), nil).ok(t)
		require.Equal(t, "approved", current["status"])
		require.Equal(t, "on_sale", current["sale_status"])
		require.Equal(t, 400, f.call(t, supplier.token, http.MethodPut, itemPath("/supplier", item, ""),
			map[string]any{"revision": current["revision"], "supply_price": "99"}).StatusCode)
		require.Equal(t, 400, f.call(t, supplier.token, http.MethodPost, itemPath("/supplier", item, "/withdraw"), nil).StatusCode)
		require.Equal(t, 0, f.call(t, supplier.token, http.MethodPost, itemPath("/supplier", item, "/delist-request"), map[string]any{"reason": "自用"}).StatusCode)
		require.Len(t, f.call(t, admin, http.MethodGet, "/admin/supply/items?delist_requested=true", nil).list(t), 1)

		// 驳回申请后保持已通过；受理下架后关闭。
		require.Equal(t, 0, f.call(t, admin, http.MethodPost, itemPath("/admin/supply", item, "/dismiss-delist-request"), map[string]any{"reason": "已排期上架"}).StatusCode)
		current = f.call(t, supplier.token, http.MethodGet, itemPath("/supplier", item, ""), nil).ok(t)
		require.Equal(t, "approved", current["status"])
		require.Equal(t, "已排期上架", current["delist_dismiss_reason"])
		require.Equal(t, 0, f.call(t, admin, http.MethodPost, itemPath("/admin/supply", item, "/delist"), map[string]any{"reason": "下架"}).StatusCode)
		require.Equal(t, "delisted", f.call(t, supplier.token, http.MethodGet, itemPath("/supplier", item, ""), nil).ok(t)["status"])
	})
}

func TestDatabaseHoldsNoPlaintext(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		supplier := f.supplier(t, admin, "alpha")
		item := f.submitted(t, supplier, "acct1")
		f.call(t, admin, http.MethodPost, itemPath("/admin/supply", item, "/reveal"), map[string]any{"reason": "核对"}).ok(t)

		tables, err := f.db.Migrator().GetTables()
		require.NoError(t, err)
		require.Contains(t, tables, "account_items")
		for _, table := range tables {
			var rows []map[string]any
			require.NoError(t, f.db.Table(table).Find(&rows).Error)
			dump := fmt.Sprintf("%s", rows)
			require.NotContains(t, dump, proofMarker, table)
			for key, secret := range credentials("acct1") {
				if !strings.HasSuffix(key, "expires_at") {
					require.NotContains(t, dump, secret, "%s.%s", table, key)
				}
			}
		}
	})
}

func TestImportReportsEveryBadRowAndWritesNothing(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		supplier := f.supplier(t, f.superAdmin(t, "admin"), "alpha")
		template := f.call(t, supplier.token, http.MethodGet, fmt.Sprintf("/supplier/specs/%d/import-template", f.specID), nil)
		require.Contains(t, template.raw, "登录账号")
		header := strings.TrimSpace(template.raw)

		row := func(name, password, price, proof string) string {
			values := credentials(name)
			return strings.Join([]string{
				values["login_account"], values["primary_email"], password, values["primary_email_url"],
				values["subscription_expires_at"], "", "", "", "", "", "", price, proof,
			}, ",")
		}
		upload := func(rows ...string) (uint, []rowError) {
			proofs, err := json.Marshal(map[string]uint{
				"a.png": f.proof(t, supplier.token, "/supplier"), "b.png": f.proof(t, supplier.token, "/supplier"),
			})
			require.NoError(t, err)
			body, contentType := multipartBody(t, map[string]string{
				"spec_id": fmt.Sprint(f.specID), "source_declared": "true", "proofs": string(proofs),
			}, "accounts.csv", []byte(header+"\n"+strings.Join(rows, "\n")))
			return f.send(supplier.token, http.MethodPost, "/supplier/batches/import", contentType, body).submitted(t)
		}

		batchID, rowErrors := upload(
			row("ok", "Pa55-ok", "10", "a.png"),
			row("ok", "", "0", "b.png"),
			row("third", "Pa55-third", "10", "missing.png"),
		)
		require.Zero(t, batchID)
		require.Equal(t, []rowError{
			{Row: 3, Field: "primary_email_password", Code: "required", Message: "必填"},
			{Row: 3, Field: "supply_price", Code: "invalid_price", Message: "供货价必须大于 0，最多两位小数"},
			{Row: 3, Field: "login_account", Code: "duplicate", Message: "重复"},
			{Row: 3, Field: "primary_email", Code: "duplicate", Message: "重复"},
			{Row: 4, Field: "payment_proof", Code: "proof_invalid", Message: "没有找到对应的付款凭证，请先上传"},
		}, rowErrors)
		require.Zero(t, f.count(t, "account_items"))

		_, rowErrors = upload(row("ok", "Pa55-ok", "10", "a.png"), row("second", "Pa55-second", "8.8", "b.png"))
		require.Empty(t, rowErrors)
		require.EqualValues(t, 2, f.count(t, "account_items"))
	})
}

func TestDisablingSupplierDelistsUnsoldItems(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		alpha, beta := f.supplier(t, admin, "alpha"), f.supplier(t, admin, "beta")
		approved, _ := f.submitted(t, alpha, "acct1"), f.submitted(t, alpha, "acct2")
		require.Equal(t, 0, f.call(t, admin, http.MethodPost, itemPath("/admin/supply", approved, "/approve"), approval(approved)).StatusCode)
		f.submitted(t, beta, "acct3")

		disabled := f.call(t, admin, http.MethodPost, fmt.Sprintf("/admin/supply/suppliers/%d/disable", alpha.id), map[string]any{"reason": "终止合作"}).ok(t)
		require.EqualValues(t, 2, disabled["delisted"])
		require.Equal(t, 403, f.call(t, alpha.token, http.MethodGet, "/supplier/items", nil).StatusCode)
		require.Len(t, f.call(t, admin, http.MethodGet, "/admin/supply/items?status=delisted", nil).list(t), 2)
		require.Len(t, f.call(t, admin, http.MethodGet, "/admin/supply/items?status=pending", nil).list(t), 1)
		// 上架前下架的号释放占用，可以由别人重新提交。
		f.submitted(t, beta, "acct1")
	})
}

func TestSelfOperatedEntryAndBatchDelist(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "admin")
		external := f.submitted(t, f.supplier(t, admin, "alpha"), "external")
		// 代录入口只对自营有效，不能借它改动或撤回外部供应商的号。
		require.Equal(t, 404, f.call(t, admin, http.MethodPut, itemPath("/admin/supply", external, ""), map[string]any{"revision": 1, "supply_price": "1"}).StatusCode)
		require.Equal(t, 404, f.call(t, admin, http.MethodPost, itemPath("/admin/supply", external, "/withdraw"), nil).StatusCode)

		body := f.submitBody(f.proof(t, admin, "/admin/supply"), credentials("own1"))
		second := f.submitBody(f.proof(t, admin, "/admin/supply"), credentials("own2"))
		body["items"] = append(body["items"].([]map[string]any), second["items"].([]map[string]any)...)
		body["items"].([]map[string]any)[0]["supply_price"] = "0"
		batchID, rowErrors := f.call(t, admin, http.MethodPost, "/admin/supply/batches", body).submitted(t)
		require.Empty(t, rowErrors)
		batchItems := fmt.Sprintf("/admin/supply/items?batch_id=%d", batchID)
		items := f.call(t, admin, http.MethodGet, batchItems, nil).list(t)
		require.Len(t, items, 2)
		require.Equal(t, true, items[0]["is_self"])
		require.Equal(t, 0, f.call(t, admin, http.MethodPost, itemPath("/admin/supply", items[0], "/approve"), approval(items[0])).StatusCode)

		delist := fmt.Sprintf("/admin/supply/batches/%d/delist", batchID)
		require.Equal(t, 400, f.call(t, admin, http.MethodPost, delist, map[string]any{"reason": ""}).StatusCode)
		require.EqualValues(t, 2, f.call(t, admin, http.MethodPost, delist, map[string]any{"reason": "来源存疑"}).ok(t)["delisted"])
		require.Len(t, f.call(t, admin, http.MethodGet, batchItems+"&status=delisted", nil).list(t), 2)
		require.Len(t, f.call(t, admin, http.MethodGet, "/admin/supply/items?status=pending", nil).list(t), 1)
		require.EqualValues(t, 2, f.count(t, "account_claims"))
	})
}

func TestServiceRefusesToRunWithoutSecretKey(t *testing.T) {
	_, err := supplyapp.NewService(supplyapp.Dependencies{AppSecretKey: "  "})
	require.ErrorIs(t, err, supplycontract.ErrSecretKeyMissing)
}
