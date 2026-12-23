package integrationtest

import (
	"fmt"
	"net/http"
	"testing"

	admindomain "github.com/dujiao-next/internal/modules/identity/admin/domain"

	"github.com/stretchr/testify/require"
)

const (
	revealRoute = "/admin/supply/items/:id/reveal"
	proofRoute  = "/admin/supply/payment-proofs/:id"
)

func (f *fixture) adminID(t *testing.T, username string) uint {
	t.Helper()
	var admin admindomain.Admin
	require.NoError(t, f.db.Where("username = ?", username).First(&admin).Error)
	return admin.ID
}

func TestOnlySuperAdminGrantsCredentialAccess(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		root := f.superAdmin(t, "boss")
		manager := f.admin(t, "manager", false, "system_admin")
		f.admin(t, "target", false)
		managerID, targetID := f.adminID(t, "manager"), f.adminID(t, "target")
		policy := func(role, object, action string) map[string]any {
			return map[string]any{"role": role, "object": object, "action": action}
		}
		rolesPath := func(id uint) string { return fmt.Sprintf("/admin/authz/admins/%d/roles", id) }
		assign := func(roles ...string) map[string]any { return map[string]any{"roles": roles} }

		for _, denied := range []map[string]any{
			policy("custom", revealRoute, "POST"),
			policy("custom", " /api/v1"+revealRoute+" ", "post"),
			policy("custom", proofRoute, "GET"),
		} {
			require.Equal(t, 403, f.call(t, manager, http.MethodPost, "/admin/authz/policies", denied).StatusCode, denied)
		}
		f.call(t, manager, http.MethodPost, "/admin/authz/policies", policy("custom", "/admin/products", "GET")).ok(t)

		f.call(t, root, http.MethodPost, "/admin/authz/policies", policy("granted", revealRoute, "POST")).ok(t)
		_, err := f.c.AuthzService.Enforcer().AddNamedGroupingPolicy("g", "role:heir", "role:granted")
		require.NoError(t, err)
		for _, role := range []string{"credential_viewer", "supply_proof_viewer", "granted", "heir", "role:heir"} {
			for _, id := range []uint{managerID, targetID} {
				require.Equal(t, 403, f.call(t, manager, http.MethodPut, rolesPath(id), assign("system_admin", role)).StatusCode, role)
			}
		}
		roles, err := f.c.AuthzService.GetAdminRoles(managerID)
		require.NoError(t, err)
		require.Equal(t, []string{"role:system_admin"}, roles, "被拒绝的分配不能改动原有角色")

		require.Equal(t, 0, f.call(t, manager, http.MethodPut, rolesPath(targetID), assign("operations")).StatusCode)
		require.Equal(t, 0, f.call(t, root, http.MethodPut, rolesPath(targetID), assign("credential_viewer")).StatusCode)
		require.Equal(t, 0, f.call(t, manager, http.MethodPut, rolesPath(targetID), assign("credential_viewer", "operations")).StatusCode,
			"保留超级管理员已授予的角色不算新的授予")

		// 不能靠重置密码冒用持有凭据权限的管理员。
		reset := map[string]any{"password": "Fictional-Pa55word"}
		targetPath := fmt.Sprintf("/admin/authz/admins/%d", targetID)
		require.Equal(t, 403, f.call(t, manager, http.MethodPut, targetPath, reset).StatusCode)
		require.Equal(t, 0, f.call(t, root, http.MethodPut, targetPath, reset).StatusCode)
		require.Equal(t, 0, f.call(t, manager, http.MethodPut, rolesPath(targetID), assign("operations")).StatusCode)
		require.Equal(t, 0, f.call(t, manager, http.MethodPut, targetPath, reset).StatusCode)
	})
}

func TestAdminAPITokenNeverReachesCredentials(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		root := f.superAdmin(t, "boss")
		item := f.submitted(t, f.supplier(t, root, "alpha"), "token1")
		f.admin(t, "holder", false, "system_admin", "credential_viewer", "supply_proof_viewer")
		holderID := f.adminID(t, "holder")
		_, secret, err := f.c.AdminAPITokenService.Create(holderID, "machine", f.product.CreatedAt.AddDate(0, 1, 0), nil)
		require.NoError(t, err)

		for _, denied := range []struct {
			method, path string
			body         any
		}{
			{http.MethodPost, itemPath("/admin/supply", item, "/reveal"), map[string]any{"reason": "核对"}},
			{http.MethodGet, fmt.Sprintf("/admin/supply/payment-proofs/%.0f", item["payment_proof_id"]), nil},
			{http.MethodPost, "/admin/authz/policies", map[string]any{"role": "custom", "object": revealRoute, "action": "POST"}},
			{http.MethodPut, fmt.Sprintf("/admin/authz/admins/%d/roles", holderID), map[string]any{"roles": []string{"credential_viewer"}}},
		} {
			reply := f.call(t, secret, denied.method, denied.path, denied.body)
			require.Equal(t, 403, reply.StatusCode, denied.path)
			require.NotContains(t, reply.raw, proofMarker)
		}
	})
}
