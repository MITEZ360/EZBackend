// Package lifecycle 维护进程级的启停状态：是否正在排空、当前在途请求数。
//
// 它只回答两个问题：还要不要接新流量，以及手上的活干完了没有。前者给
// 就绪探针和负载均衡用，后者给优雅停机用。不涉及任何业务语义，因此不需要
// 知道模块、路由或数据库的存在。
package lifecycle

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

// State 是进程生命周期状态。零值不可用，必须用 New 创建。
type State struct {
	draining atomic.Bool
	inflight atomic.Int64
	beganAt  atomic.Int64 // 进入 draining 的 UnixNano；0 表示从未进入
}

// New 创建状态对象。
func New() *State { return &State{} }

// BeginDrain 标记进程进入排空状态。
//
// 幂等：重复调用保留第一次的时间戳。进入排空后进程仍然正常服务，
// 只是就绪探针开始报 503——"不再接新流量"与"不再处理请求"是两件事，
// 后者要等 HTTP 服务器真正关闭监听才开始。
func (s *State) BeginDrain() {
	if s == nil {
		return
	}
	s.draining.Store(true)
	s.beganAt.CompareAndSwap(0, time.Now().UnixNano())
}

// Draining 返回是否已进入排空。
func (s *State) Draining() bool {
	return s != nil && s.draining.Load()
}

// Inflight 返回当前正在处理的请求数。
func (s *State) Inflight() int64 {
	if s == nil {
		return 0
	}
	return s.inflight.Load()
}

// DrainSince 返回进入排空的时刻；未进入时返回零值。
func (s *State) DrainSince() time.Time {
	if s == nil {
		return time.Time{}
	}
	if n := s.beganAt.Load(); n > 0 {
		return time.Unix(0, n)
	}
	return time.Time{}
}

// Enter 记录一个请求开始，返回的函数负责收尾。
//
// 返回的 done 是幂等的：中间件里 defer 调用一次，处理函数若自行提前
// 调用也不会把计数减成负数。
func (s *State) Enter() func() {
	if s == nil {
		return func() {}
	}
	s.inflight.Add(1)
	var once sync.Once
	return func() { once.Do(func() { s.inflight.Add(-1) }) }
}

// WaitIdle 轮询等待在途请求归零。
//
// 不用条件变量：请求数是单调变化的计数，等到 0 之后仍可能有新请求进来
// （例如正在关闭监听的那一瞬间），条件变量会漏掉这类"归零后又涨"的情况。
// 轮询 20ms 的代价可以忽略，行为却与观测值一致。
//
// 到 deadline 仍未归零返回 ctx 的 Err，由调用方决定是否强关。
func (s *State) WaitIdle(ctx context.Context) error {
	if s == nil {
		return nil
	}
	const interval = 20 * time.Millisecond
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if s.Inflight() <= 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
