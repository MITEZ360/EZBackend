// Package cache 统一缓存接口：生产使用 Redis，未启用时自动降级为进程内 LRU，
// 保证单机部署零外部依赖即可运行。
package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	lru "github.com/hashicorp/golang-lru/v2/expirable"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"github.com/MITEZ360/tenon/internal/platform/config"
)

// ErrMiss 表示缓存未命中。
var ErrMiss = errors.New("cache: 未命中")

// Cache 是缓存抽象，值统一为字节切片以兼容任意序列化格式。
type Cache interface {
	Get(ctx context.Context, key string) ([]byte, error)
	Set(ctx context.Context, key string, val []byte, ttl time.Duration) error
	Delete(ctx context.Context, keys ...string) error
	Exists(ctx context.Context, key string) (bool, error)
	Incr(ctx context.Context, key string, delta int64) (int64, error)
	Expire(ctx context.Context, key string, ttl time.Duration) error
	TTL(ctx context.Context, key string) (time.Duration, error)
	Kind() string
	Close() error
}

// New 依据 Redis 配置创建缓存实例（兼容既有调用方，不含 Cloudflare KV 选择）。
//
// 启用规则：显式 enabled 优先，未配置时 addr 非空即启用。
// 连接失败默认直接返回错误（配置了却连不上，静默降级会让多实例状态分裂）；
// 只有 optional: true 时才退回进程内缓存。
func New(cfg config.Redis, log *zap.Logger) (Cache, error) {
	return NewWith(cfg, config.Cache{}, log)
}

// NewForConfig 依据完整配置选择缓存后端：cache.type=auto 时按 Redis / Cloudflare KV
// 配置自动判定，都没有则使用进程内 LRU。
func NewForConfig(c *config.Config, log *zap.Logger) (Cache, error) {
	if c == nil {
		return New(config.Redis{}, log)
	}
	return NewWith(c.Redis, c.Cache, log)
}

// NewWith 是 NewForConfig 的显式参数版本，便于测试与装配。
func NewWith(redisCfg config.Redis, cacheCfg config.Cache, log *zap.Logger) (Cache, error) {
	if log == nil {
		log = zap.NewNop()
	}
	size := redisCfg.LocalSize
	if size <= 0 {
		size = 100000
	}
	kind := cacheCfg.ResolveKind()
	switch kind {
	case "local":
		log.Info("缓存使用进程内 LRU（显式配置）", zap.Int("capacity", size))
		return newLocal(size), nil
	case "redis":
		return newRedis(redisCfg, log)
	case "cloudflare_kv":
		return openCloudflareKV(cacheCfg.KV, size, log)
	case "auto":
		if redisCfg.UseRedis() && cacheCfg.KV.Configured() {
			return nil, fmt.Errorf("同时配置了 redis 与 cache.kv，请设置 cache.type（redis / cloudflare_kv）明确选择")
		}
		if cacheCfg.KV.Configured() {
			return openCloudflareKV(cacheCfg.KV, size, log)
		}
		if cacheCfg.KV.Any() {
			return nil, fmt.Errorf("cache.kv 配置不完整：需要同时填写 account_id、namespace_id 与 api_token")
		}
		if !redisCfg.UseRedis() {
			log.Info("缓存使用进程内 LRU（未配置 Redis / Cloudflare KV）", zap.Int("capacity", size))
			return newLocal(size), nil
		}
		return newRedis(redisCfg, log)
	default:
		return nil, fmt.Errorf("不支持的缓存类型: %s（可选 auto / local / redis / cloudflare_kv）", cacheCfg.Type)
	}
}

// openCloudflareKV 创建 Cloudflare KV 缓存；optional 为 true 且连接/鉴权失败时
// 降级为进程内缓存，与 Redis optional 语义一致。
func openCloudflareKV(cfg config.CloudflareKV, localSize int, log *zap.Logger) (Cache, error) {
	kv, err := newCloudflareKV(cfg, log)
	if err != nil {
		if cfg.Optional {
			log.Warn("Cloudflare KV 初始化失败，按 optional 配置降级为进程内缓存", zap.Error(err))
			return newLocal(localSize), nil
		}
		return nil, err
	}
	return kv, nil
}

func newRedis(cfg config.Redis, log *zap.Logger) (Cache, error) {
	addr := cfg.EffectiveAddr()
	rdb := redis.NewClient(&redis.Options{
		Addr:         addr,
		Username:     cfg.Username,
		Password:     cfg.Password,
		DB:           cfg.DB,
		PoolSize:     atLeast(cfg.PoolSize, 16),
		DialTimeout:  orDefaultDuration(cfg.DialTimeout, 3*time.Second),
		ReadTimeout:  orDefaultDuration(cfg.ReadTimeout, 3*time.Second),
		WriteTimeout: orDefaultDuration(cfg.ReadTimeout, 3*time.Second),
	})
	ctx, cancel := context.WithTimeout(context.Background(), orDefaultDuration(cfg.DialTimeout, 3*time.Second))
	defer cancel()
	if err := rdb.Ping(ctx).Err(); err != nil {
		_ = rdb.Close()
		if cfg.Optional {
			log.Warn("Redis 连接失败，按 optional 配置降级为进程内缓存",
				zap.String("addr", addr), zap.Error(err))
			size := cfg.LocalSize
			if size <= 0 {
				size = 100000
			}
			return newLocal(size), nil
		}
		return nil, fmt.Errorf("连接 Redis 失败（%s）: %w", addr, err)
	}
	log.Info("缓存已启用 Redis", zap.String("addr", addr), zap.Int("db", cfg.DB), zap.String("prefix", cfg.Prefix))
	return &redisCache{rdb: rdb, prefix: cfg.Prefix}, nil
}

func atLeast(v, min int) int {
	if v < min {
		return min
	}
	return v
}

func orDefaultDuration(v, def time.Duration) time.Duration {
	if v <= 0 {
		return def
	}
	return v
}

// ---- Redis 实现 ----

type redisCache struct {
	rdb    *redis.Client
	prefix string
}

func (r *redisCache) key(k string) string {
	if r.prefix == "" {
		return k
	}
	return r.prefix + ":" + k
}

func (r *redisCache) Get(ctx context.Context, key string) ([]byte, error) {
	b, err := r.rdb.Get(ctx, r.key(key)).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, ErrMiss
	}
	return b, err
}

func (r *redisCache) Set(ctx context.Context, key string, val []byte, ttl time.Duration) error {
	return r.rdb.Set(ctx, r.key(key), val, ttl).Err()
}

func (r *redisCache) Delete(ctx context.Context, keys ...string) error {
	if len(keys) == 0 {
		return nil
	}
	full := make([]string, len(keys))
	for i, k := range keys {
		full[i] = r.key(k)
	}
	return r.rdb.Del(ctx, full...).Err()
}

func (r *redisCache) Exists(ctx context.Context, key string) (bool, error) {
	n, err := r.rdb.Exists(ctx, r.key(key)).Result()
	return n > 0, err
}

func (r *redisCache) Incr(ctx context.Context, key string, delta int64) (int64, error) {
	return r.rdb.IncrBy(ctx, r.key(key), delta).Result()
}

func (r *redisCache) Expire(ctx context.Context, key string, ttl time.Duration) error {
	return r.rdb.Expire(ctx, r.key(key), ttl).Err()
}

func (r *redisCache) TTL(ctx context.Context, key string) (time.Duration, error) {
	return r.rdb.TTL(ctx, r.key(key)).Result()
}

func (r *redisCache) Kind() string { return "redis" }

func (r *redisCache) Close() error { return r.rdb.Close() }

// ---- 进程内 LRU 实现 ----

// localItem 保存值与绝对过期时间，避免为每个键创建定时器。
type localItem struct {
	val []byte
	exp int64 // 毫秒时间戳，0 表示永不过期
}

type localCache struct {
	lru *lru.LRU[string, localItem]
	mu  sync.Mutex
	// size 是构造时的容量，管理端展示用；hits/misses 便于计算命中率。
	size   int
	hits   atomic.Int64
	misses atomic.Int64
}

func newLocal(size int) *localCache {
	return &localCache{
		lru:  lru.NewLRU[string, localItem](size, nil, 0),
		size: size,
	}
}

func (l *localCache) Get(_ context.Context, key string) ([]byte, error) {
	v, ok := l.lru.Get(key)
	if !ok {
		l.misses.Add(1)
		return nil, ErrMiss
	}
	if v.exp > 0 && v.exp <= time.Now().UnixMilli() {
		l.lru.Remove(key)
		l.misses.Add(1)
		return nil, ErrMiss
	}
	l.hits.Add(1)
	return v.val, nil
}

func (l *localCache) Set(_ context.Context, key string, val []byte, ttl time.Duration) error {
	it := localItem{val: val}
	if ttl > 0 {
		it.exp = time.Now().Add(ttl).UnixMilli()
	}
	l.lru.Add(key, it)
	return nil
}

func (l *localCache) Delete(_ context.Context, keys ...string) error {
	for _, k := range keys {
		l.lru.Remove(k)
	}
	return nil
}

func (l *localCache) Exists(ctx context.Context, key string) (bool, error) {
	_, err := l.Get(ctx, key)
	if errors.Is(err, ErrMiss) {
		return false, nil
	}
	return err == nil, err
}

func (l *localCache) Incr(_ context.Context, key string, delta int64) (int64, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now().UnixMilli()
	var n int64
	exp := int64(0)
	if old, ok := l.lru.Get(key); ok {
		// 已过期的计数视为不存在：从 0 重新累加，不能沿用旧值或旧过期时间。
		if old.exp == 0 || old.exp > now {
			if len(old.val) > 0 {
				if err := json.Unmarshal(old.val, &n); err != nil {
					return 0, fmt.Errorf("cache: key %s 的值不是整数，无法自增: %w", key, err)
				}
			}
			exp = old.exp
		}
	}
	n += delta
	b, _ := json.Marshal(n)
	l.lru.Add(key, localItem{val: b, exp: exp})
	return n, nil
}

func (l *localCache) Expire(_ context.Context, key string, ttl time.Duration) error {
	v, ok := l.lru.Get(key)
	if !ok || ttl <= 0 {
		return nil
	}
	v.exp = time.Now().Add(ttl).UnixMilli()
	l.lru.Add(key, v)
	return nil
}

func (l *localCache) TTL(_ context.Context, key string) (time.Duration, error) {
	v, ok := l.lru.Get(key)
	if !ok {
		return 0, ErrMiss
	}
	if v.exp == 0 {
		return -1, nil
	}
	return time.Until(time.UnixMilli(v.exp)), nil
}

func (l *localCache) Kind() string { return "local" }

func (l *localCache) Close() error {
	l.lru.Purge()
	return nil
}

// ---- 便捷方法 ----

// GetJSON 读取并反序列化，未命中返回 (false, nil)。
func GetJSON(ctx context.Context, c Cache, key string, dst any) (bool, error) {
	b, err := c.Get(ctx, key)
	if err != nil {
		if errors.Is(err, ErrMiss) {
			return false, nil
		}
		return false, err
	}
	if err := json.Unmarshal(b, dst); err != nil {
		return false, err
	}
	return true, nil
}

// SetJSON 序列化并写入。
func SetJSON(ctx context.Context, c Cache, key string, val any, ttl time.Duration) error {
	b, err := json.Marshal(val)
	if err != nil {
		return err
	}
	return c.Set(ctx, key, b, ttl)
}

// Remember 缓存读取模式：命中直接返回，未命中调用 loader 并回填。
func Remember(ctx context.Context, c Cache, key string, ttl time.Duration, dst any, loader func() (any, error)) error {
	if ok, err := GetJSON(ctx, c, key, dst); err == nil && ok {
		return nil
	}
	val, err := loader()
	if err != nil {
		return err
	}
	if err := SetJSON(ctx, c, key, val, ttl); err != nil {
		return err
	}
	b, err := json.Marshal(val)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, dst)
}

// Lock 获取分布式锁（Redis SET NX），返回释放函数。
// 未启用 Redis 时退化为进程内互斥锁，语义保持一致，便于单机部署。
func Lock(ctx context.Context, c Cache, key string, ttl time.Duration) (func(), bool) {
	if rc, ok := c.(*redisCache); ok {
		token := fmt.Sprintf("%d", time.Now().UnixNano())
		okSet, err := rc.rdb.SetNX(ctx, rc.key("lock:"+key), token, ttl).Result()
		if err != nil || !okSet {
			return func() {}, false
		}
		release := func() {
			script := `if redis.call("get", KEYS[1]) == ARGV[1] then return redis.call("del", KEYS[1]) else return 0 end`
			_ = rc.rdb.Eval(context.Background(), script, []string{rc.key("lock:" + key)}, token).Err()
		}
		return release, true
	}
	return lockLocal(key, ttl)
}

// localLock 是进程内锁的持有记录。
type localLock struct {
	token string
	exp   time.Time
}

var localLocks sync.Map // key -> localLock

// lockLocal 在单进程内模拟 SET NX 语义，过期后可被重新抢占。
func lockLocal(key string, ttl time.Duration) (func(), bool) {
	if ttl <= 0 {
		ttl = time.Minute
	}
	now := time.Now()
	mine := localLock{token: fmt.Sprintf("%d", time.Now().UnixNano()), exp: now.Add(ttl)}
	for {
		actual, loaded := localLocks.LoadOrStore(key, mine)
		if !loaded {
			return func() { localLocks.CompareAndDelete(key, mine) }, true
		}
		cur, ok := actual.(localLock)
		if !ok || now.After(cur.exp) {
			if localLocks.CompareAndSwap(key, actual, mine) {
				return func() { localLocks.CompareAndDelete(key, mine) }, true
			}
			continue
		}
		return func() {}, false
	}
}
