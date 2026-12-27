package cache

import (
	"context"
	"testing"
	"time"
)

func TestLocalCacheIncrExpiredResetsAndSetClearsCounter(t *testing.T) {
	ctx := context.Background()
	c := newLocalCache(t)
	if v, _ := c.Incr(ctx, "k", 1); v != 1 {
		t.Fatalf("首次应为 1，实际 %d", v)
	}
	if v, _ := c.Incr(ctx, "k", 1); v != 2 {
		t.Fatalf("应累加到 2，实际 %d", v)
	}
	if err := c.Expire(ctx, "k", 20*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	time.Sleep(40 * time.Millisecond)
	if v, _ := c.Incr(ctx, "k", 1); v != 1 {
		t.Fatalf("过期后应从 1 重新计数，实际 %d", v)
	}
	// Set 覆盖计数后，Incr 应从新值 0 开始累加，而不是沿用旧计数。
	_ = c.Set(ctx, "n", []byte(`100`), time.Minute)
	if v, _ := c.Incr(ctx, "n", 1); v != 101 {
		t.Fatalf("Set 后 Incr 应基于缓存值累加，实际 %d", v)
	}
	_ = c.Delete(ctx, "n")
	if v, _ := c.Incr(ctx, "n", 1); v != 1 {
		t.Fatalf("Delete 后应重新从 1 计数，实际 %d", v)
	}
}

func TestLocalLimiterCapacityBounded(t *testing.T) {
	l := newLocalLimiter(100, 100)
	ctx := context.Background()
	for i := 0; i < localLimiterMaxKeys+200; i++ {
		_, _ = l.Allow(ctx, "k"+itoa(i))
	}
	if got := l.buckets.Len(); got > localLimiterMaxKeys {
		t.Fatalf("限流桶数量应封顶 %d，实际 %d", localLimiterMaxKeys, got)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
