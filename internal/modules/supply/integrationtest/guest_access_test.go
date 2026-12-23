package integrationtest

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

func (f *fixture) guestAccounts(b buyer, orderNo, remoteAddr, forwardedFor string) reply {
	request := httptest.NewRequest(http.MethodGet, "/api/v1/guest/orders/"+orderNo+"/accounts", nil)
	request.Header.Set("Authorization", b.authorization())
	request.RemoteAddr = remoteAddr
	if forwardedFor != "" {
		request.Header.Set("X-Forwarded-For", forwardedFor)
		request.Header.Set("X-Real-IP", forwardedFor)
	}
	return f.do(request)
}

func TestGuestCredentialEndpointLimitsRequestsPerAddress(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		buyer := guest("limited@example.com")
		for i := range 10 {
			got := f.guestAccounts(buyer, "DJLIMIT"+strconv.Itoa(i), "198.51.100.7:1000", "203.0.113."+strconv.Itoa(i))
			require.Equal(t, 404, got.StatusCode, got.raw)
		}
		forged := f.guestAccounts(buyer, "DJLIMIT10", "198.51.100.7:1000", "203.0.113.200")
		require.Equal(t, http.StatusTooManyRequests, forged.http.Code, "未受信任的转发头不能换来新的额度")
		require.NotEmpty(t, forged.http.Header().Get("Retry-After"))

		require.Equal(t, 404, f.guestAccounts(buyer, "DJOTHER", "198.51.100.8:1000", "").StatusCode)
		for i := range 10 {
			f.guestAccounts(buyer, "DJV6"+strconv.Itoa(i), "[2001:db8:1:1::"+strconv.Itoa(i+1)+"]:1000", "")
		}
		require.Equal(t, http.StatusTooManyRequests, f.guestAccounts(buyer, "DJV610", "[2001:db8:1:1:ffff::1]:1000", "").http.Code,
			"同一个 IPv6 /64 网段共用额度")
	})
}

func TestGuestOrderLocksAfterFiveWrongPasswords(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		admin := f.superAdmin(t, "reviewer")
		f.listed(t, admin, f.supplier(t, admin, "alpha"), "locked")
		owner := guest("owner@example.com")
		order := f.placed(t, owner, 1)
		wrong := buyer{email: owner.email, password: "wrong-Pa55"}
		child := order.Children[0].OrderNo

		detail := func(b buyer, orderNo string) reply { return f.as(b, http.MethodGet, "/orders/"+orderNo, nil) }
		for range 4 {
			require.Equal(t, 404, detail(wrong, order.OrderNo).StatusCode)
		}
		require.Equal(t, 0, detail(owner, order.OrderNo).StatusCode, "没到上限时正确密码仍可用，并清零计数")

		// 不同接口、父子订单号共用一份计数。
		existing := []reply{
			detail(wrong, order.OrderNo),
			f.guestAccounts(wrong, child, "198.51.100.20:1", ""),
			f.as(wrong, http.MethodGet, "/payments/latest?order_no="+order.OrderNo, nil),
			f.as(wrong, http.MethodPost, "/payments", map[string]any{"order_no": order.OrderNo, "channel_id": 1}),
			f.guestAccounts(wrong, order.OrderNo, "198.51.100.21:1", ""),
			detail(wrong, order.OrderNo),
		}
		missing := make([]reply, 0, len(existing))
		for range existing {
			missing = append(missing, detail(wrong, "DJ20260101000000000000"))
		}
		for i := range existing {
			require.Equal(t, missing[i].http.Code, existing[i].http.Code, existing[i].raw)
			require.Equal(t, missing[i].Msg, existing[i].Msg, "提示不能透露订单是否存在")
		}
		require.Equal(t, http.StatusTooManyRequests, existing[5].http.Code)
		require.Equal(t, http.StatusTooManyRequests, detail(owner, order.OrderNo).http.Code, "锁定期间正确密码也不能查")
	})
}

func TestGuestOrderListLocksAfterFiveWrongPasswords(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, f *fixture) {
		wrong := guest("nobody@example.com")
		for range 5 {
			require.Equal(t, 0, f.as(wrong, http.MethodGet, "/orders", nil).StatusCode)
		}
		require.Equal(t, http.StatusTooManyRequests, f.as(wrong, http.MethodGet, "/orders", nil).http.Code)
	})
}
