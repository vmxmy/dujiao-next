package guestguard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sync"
	"time"

	"github.com/dujiao-next/internal/cache"
	"github.com/dujiao-next/internal/logger"
	ordercontract "github.com/dujiao-next/internal/modules/order/contract"

	"github.com/redis/go-redis/v9"
)

const (
	// MaxFailures 是锁定前允许连续输错的次数。
	MaxFailures = 5
	// LockDuration 从最后一次输错起算。
	LockDuration = 15 * time.Minute

	redisTimeout    = 2 * time.Second
	maxLocalEntries = 100000
)

// attemptScript 在同一步里检查锁定并登记尝试：并发猜测不能在计数更新前一起通过。
// 返回 0 表示允许，否则返回剩余锁定秒数。
var attemptScript = redis.NewScript(`
if tonumber(redis.call("GET", KEYS[1]) or "0") >= tonumber(ARGV[1]) then
	return math.max(redis.call("TTL", KEYS[1]), 1)
end
redis.call("INCR", KEYS[1])
redis.call("EXPIRE", KEYS[1], ARGV[2])
return 0
`)

type attempts struct {
	count     int
	expiresAt time.Time
}

// Guard 用 Redis 计数；Redis 未启用或出错时退回进程内计数，此时只对当前实例生效。
type Guard struct {
	now   func() time.Time
	mu    sync.Mutex
	local map[string]attempts
}

var _ ordercontract.GuestAccessGuard = (*Guard)(nil)

func New() *Guard {
	return &Guard{now: time.Now, local: make(map[string]attempts)}
}

func (g *Guard) Attempt(subject string) error {
	key := guardKey(subject)
	if client := cache.Client(); client != nil {
		ctx, cancel := context.WithTimeout(context.Background(), redisTimeout)
		defer cancel()
		wait, err := attemptScript.Run(ctx, client, []string{key}, MaxFailures, int(LockDuration.Seconds())).Int()
		if err == nil {
			return locked(wait)
		}
		logger.Warnw("guest_access_guard_redis_fallback", "error", err)
	}
	return locked(g.attemptLocal(key))
}

func (g *Guard) Succeed(subject string) {
	key := guardKey(subject)
	if client := cache.Client(); client != nil {
		ctx, cancel := context.WithTimeout(context.Background(), redisTimeout)
		defer cancel()
		if err := client.Del(ctx, key).Err(); err != nil {
			logger.Warnw("guest_access_guard_reset_failed", "error", err)
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.local, key)
}

func (g *Guard) attemptLocal(key string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	entry, ok := g.local[key]
	if ok && !now.Before(entry.expiresAt) {
		entry, ok = attempts{}, false
	}
	if entry.count >= MaxFailures {
		return max(int(entry.expiresAt.Sub(now).Seconds()), 1)
	}
	if !ok && len(g.local) >= maxLocalEntries {
		for existing, value := range g.local {
			if !now.Before(value.expiresAt) {
				delete(g.local, existing)
			}
		}
		// 不淘汰仍有效的计数，否则可以用大量不存在的订单号挤掉目标订单的计数。
		if len(g.local) >= maxLocalEntries {
			return int(LockDuration.Seconds())
		}
	}
	g.local[key] = attempts{count: entry.count + 1, expiresAt: now.Add(LockDuration)}
	return 0
}

func locked(waitSeconds int) error {
	if waitSeconds <= 0 {
		return nil
	}
	return &ordercontract.GuestAccessLockedError{RetryAfter: waitSeconds}
}

// guardKey 只写入摘要：邮箱与订单号不进入 Redis，超长输入也不会放大键。
func guardKey(subject string) string {
	digest := sha256.Sum256([]byte(subject))
	return fmt.Sprintf("dj:guest_access:%s", hex.EncodeToString(digest[:]))
}
