package guestguard

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	ordercontract "github.com/dujiao-next/internal/modules/order/contract"

	"github.com/stretchr/testify/require"
)

func TestLocalGuardUnlocksAfterLockDuration(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	guard := New()
	guard.now = func() time.Time { return now }

	var allowed atomic.Int64
	var group sync.WaitGroup
	for range 50 {
		group.Go(func() {
			if guard.Attempt("order:A") == nil {
				allowed.Add(1)
			}
		})
	}
	group.Wait()
	require.EqualValues(t, MaxFailures, allowed.Load(), "并发猜测不能超过上限")

	var locked *ordercontract.GuestAccessLockedError
	require.True(t, errors.As(guard.Attempt("order:A"), &locked))
	require.Equal(t, int(LockDuration.Seconds()), locked.RetryAfter)
	require.NoError(t, guard.Attempt("order:B"))

	now = now.Add(LockDuration)
	require.NoError(t, guard.Attempt("order:A"))
}
