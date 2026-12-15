package bootstrap

import (
	"sync"

	"github.com/MITEZ360/tenon/pkg/gov"
)

// snapshotHub 把治理快照广播给订阅的模块（如 configclient）。
//
// 一个进程只保留一条到控制面的订阅通道（App.govCli）；模块不各自建连接，
// 而是通过这个中心登记回调。Subscribe 时如果已经有最近一份快照会立即补投，
// 避免模块装配晚于首拉时收不到初始配置。
type snapshotHub struct {
	mu     sync.Mutex
	nextID int
	subs   map[int]func(*gov.Snapshot)
	last   *gov.Snapshot
}

func newSnapshotHub() *snapshotHub {
	return &snapshotHub{subs: map[int]func(*gov.Snapshot){}}
}

// Subscribe 注册回调并返回注销函数（可重复调用）。
func (h *snapshotHub) Subscribe(fn func(*gov.Snapshot)) (cancel func()) {
	if h == nil || fn == nil {
		return func() {}
	}
	h.mu.Lock()
	h.nextID++
	id := h.nextID
	h.subs[id] = fn
	last := h.last
	h.mu.Unlock()
	if last != nil {
		fn(last)
	}
	return func() {
		h.mu.Lock()
		delete(h.subs, id)
		h.mu.Unlock()
	}
}

// publish 记录最新快照并同步分发给当前订阅者。回调里不要阻塞。
func (h *snapshotHub) publish(s *gov.Snapshot) {
	if h == nil || s == nil {
		return
	}
	h.mu.Lock()
	h.last = s
	callbacks := make([]func(*gov.Snapshot), 0, len(h.subs))
	for _, fn := range h.subs {
		callbacks = append(callbacks, fn)
	}
	h.mu.Unlock()
	for _, fn := range callbacks {
		fn(s)
	}
}

// 编译期确认 hub 满足模块侧契约。
var _ interface {
	Subscribe(func(*gov.Snapshot)) func()
} = (*snapshotHub)(nil)
