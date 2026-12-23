package contract

import "errors"

// ErrGuestAccessLocked 表示查单密码连续输错过多，暂时锁定。
var ErrGuestAccessLocked = errors.New("order: guest access is temporarily locked")

// ErrRefundExpired 表示订单已超过后台设置的可退款期限。
var ErrRefundExpired = errors.New("order refund expired")

// GuestAccessLockedError 携带剩余锁定秒数。不存在的订单同样会锁定，因此它不透露订单是否存在。
type GuestAccessLockedError struct {
	RetryAfter int
}

func (e *GuestAccessLockedError) Error() string { return ErrGuestAccessLocked.Error() }

func (e *GuestAccessLockedError) Is(target error) bool { return target == ErrGuestAccessLocked }

// GuestAccessGuard 限制对同一对象反复猜测查单密码。
type GuestAccessGuard interface {
	// Attempt 在验证前登记一次尝试；已锁定时返回 *GuestAccessLockedError。
	Attempt(subject string) error
	// Succeed 在验证成功后清零。
	Succeed(subject string)
}
