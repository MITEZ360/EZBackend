// Package notify 提供轻量的跨实例失效广播：单机零依赖走进程内 fan-out，
// 配置了 Redis 时走 Redis Pub/Sub。只传"某类数据变了"的信号，不承载业务
// 载荷；消费方收到信号后自行回源，低频轮询保留作为断线兜底。
package notify

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"github.com/MITEZ360/tenon/internal/platform/config"
)

// 主题常量集中定义，避免生产方与消费方写字面量漂移。
const (
	TopicRoutePolicy   = "route_policy"
	TopicGovRevision   = "gov_revision"
	TopicRuntimeConfig = "runtime_config"
)

// Bus 是进程内 / Redis 统一失效总线。
type Bus struct {
	log    *zap.Logger
	rdb    *redis.Client
	prefix string
	local  *localHub
	closed atomic.Bool
}

// New 按缓存配置创建总线：未配置 Redis 时只在本进程内广播（单机足够）；
// 配置了 Redis 时连同一实例，Redis 失败降级为进程内并记录告警（cache.New
// 已经做过硬校验，这里通常只会成功）。
func New(cfg config.Redis, log *zap.Logger) *Bus {
	if log == nil {
		log = zap.NewNop()
	}
	b := &Bus{log: log, local: newLocalHub(log)}
	if !cfg.UseRedis() {
		return b
	}
	rdb := redis.NewClient(&redis.Options{
		Addr:         cfg.EffectiveAddr(),
		Username:     cfg.Username,
		Password:     cfg.Password,
		DB:           cfg.DB,
		PoolSize:     4,
		DialTimeout:  3 * time.Second,
		ReadTimeout:  3 * time.Second,
		WriteTimeout: 3 * time.Second,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := rdb.Ping(ctx).Err(); err != nil {
		_ = rdb.Close()
		log.Warn("跨实例失效广播 Redis 连接失败，降级为进程内广播", zap.Error(err))
		return b
	}
	b.rdb = rdb
	b.prefix = cfg.Prefix
	return b
}

func (b *Bus) channel(topic string) string { return b.prefix + "notify:" + topic }

// Publish 广播一个失效信号。
func (b *Bus) Publish(ctx context.Context, topic string) {
	if b == nil || b.closed.Load() {
		return
	}
	if b.rdb != nil {
		if err := b.rdb.Publish(ctx, b.channel(topic), "1").Err(); err != nil {
			b.log.Warn("发布失效信号失败", zap.String("topic", topic), zap.Error(err))
		}
		return
	}
	b.local.Publish(topic)
}

// Subscribe 注册主题回调，返回注销函数。
func (b *Bus) Subscribe(topic string, fn func()) (cancel func()) {
	if b == nil || fn == nil {
		return func() {}
	}
	if b.rdb == nil {
		return b.local.Subscribe(topic, fn)
	}
	ctx, stop := context.WithCancel(context.Background())
	ps := b.rdb.Subscribe(ctx, b.channel(topic))
	done := make(chan struct{})
	go func() {
		defer close(done)
		ch := ps.Channel()
		for {
			select {
			case <-ctx.Done():
				return
			case _, ok := <-ch:
				if !ok {
					return
				}
				safeCall(b.log, topic, fn)
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			stop()
			_ = ps.Close()
			<-done
		})
	}
}

// Close 关闭 Redis 连接并停止本地订阅。
func (b *Bus) Close() {
	if b == nil || !b.closed.CompareAndSwap(false, true) {
		return
	}
	if b.rdb != nil {
		_ = b.rdb.Close()
	}
	b.local.Close()
}

func safeCall(log *zap.Logger, topic string, fn func()) {
	defer func() {
		if r := recover(); r != nil {
			log.Error("失效广播回调 panic", zap.String("topic", topic), zap.Any("panic", r))
		}
	}()
	fn()
}

type localHub struct {
	mu     sync.Mutex
	log    *zap.Logger
	next   uint64
	subs   map[string]map[uint64]func()
	closed bool
}

func newLocalHub(log *zap.Logger) *localHub {
	return &localHub{log: log, subs: map[string]map[uint64]func(){}}
}

func (h *localHub) Publish(topic string) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	list := make([]func(), 0, len(h.subs[topic]))
	for _, fn := range h.subs[topic] {
		list = append(list, fn)
	}
	h.mu.Unlock()
	for _, fn := range list {
		f := fn
		go func() { safeCall(h.log, topic, f) }()
	}
}

func (h *localHub) Subscribe(topic string, fn func()) func() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return func() {}
	}
	if h.subs[topic] == nil {
		h.subs[topic] = map[uint64]func(){}
	}
	h.next++
	id := h.next
	h.subs[topic][id] = fn
	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.subs[topic], id)
	}
}

func (h *localHub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	h.subs = map[string]map[uint64]func(){}
}
