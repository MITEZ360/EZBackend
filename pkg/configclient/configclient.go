// Package configclient 是配置中心客户端 SDK。
//
// 配置中心把业务配置按命名空间发布到治理快照的 config:<namespace> 分区。
// 这个包负责把分区解码、按名称空间与作用域过滤成调用方能看的键值表，并在
// 内容变化时通知订阅者。它不依赖 Tenon 运行时，任何 Go 服务都可以直接用：
//
//	cli := configclient.New(configclient.Config{
//	    ControlURL: "http://127.0.0.1:9020",
//	    Token:      os.Getenv("TENON_INTERNAL_TOKEN"),
//	    Service:    "tenon-core",
//	})
//	cli.Start(ctx)
//	debug := cli.Value("app", "feature.debug", "off")
//
// 不接入配置中心的服务不需要这个包：配置来自本地文件或运行参数即可独立运行。
// Tenon 服务通过可选的 configclient 模块拿到同一个客户端（快照由框架的治理
// 订阅通道推给它，不另建连接）。
package configclient

import (
	"context"
	"encoding/json"
	"maps"
	"sort"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/MITEZ360/tenon/pkg/gov"
)

// Config 是客户端参数。
//
// 只需 Service/Namespaces 与（独立接入时的）ControlURL/Token。其它字段留空
// 时使用 gov 客户端的默认行为：5s 轮询、无本地缓存文件。
type Config struct {
	// Service 用于匹配 scope=service 的配置项；留空只接收 global 配置。
	Service string
	// Namespaces 限定只接收哪些命名空间；留空表示全部。
	Namespaces []string
	// ControlURL 配置中心（治理面）地址；留空时 Start 为空操作，只等外部
	// 通过 ApplySnapshot 喂快照（Tenon 模块走这条路径）。
	ControlURL string
	// Token 内部接口令牌，与控制面 security.internal_token 一致。
	Token string
	// InstanceID 随快照请求上报，用于灰度与排障。
	InstanceID string
	// PollInterval 兜底轮询间隔；SSE 可用时更快。
	PollInterval time.Duration
	// SnapshotFile 本地快照文件，控制面不可用时靠它启动。
	SnapshotFile string
	Logger       *zap.Logger
}

// ChangeFunc 是配置变更回调：namespace 对应一次变化，values 是该命名空间
// 过滤后的全部键值（命名空间被删除时为空表）。用类型别名而不是新类型，
// 这样 OnChange 与 modulekit.ConfigClient 合同的函数签名完全一致。
type ChangeFunc = func(namespace string, values map[string]string)

// Client 是配置中心客户端。所有读取路径无锁竞争：值表整体原子替换，
// 回调里拿到的 map 是副本，调用方可以安全持有与修改。
type Client struct {
	cfg    Config
	onlyNS map[string]struct{}
	log    *zap.Logger

	mu      sync.RWMutex
	values  map[string]map[string]string
	subs    map[int]ChangeFunc
	nextSub int
	govCli  *gov.Client
}

// New 创建客户端。此时不建立任何网络连接，Start 或 ApplySnapshot 后才生效。
func New(cfg Config) *Client {
	log := cfg.Logger
	if log == nil {
		log = zap.NewNop()
	}
	var only map[string]struct{}
	if len(cfg.Namespaces) > 0 {
		only = make(map[string]struct{}, len(cfg.Namespaces))
		for _, ns := range cfg.Namespaces {
			if ns = strings.TrimSpace(ns); ns != "" {
				only[ns] = struct{}{}
			}
		}
	}
	return &Client{cfg: cfg, onlyNS: only, log: log, values: map[string]map[string]string{}}
}

// Start 以独立方式订阅配置中心：内置轮询与 SSE，首次拉取同步完成后返回。
// 控制面不可用时保留本地快照并继续重试；未配置 ControlURL 时为空操作。
func (c *Client) Start(ctx context.Context) {
	if c == nil {
		return
	}
	if strings.TrimSpace(c.cfg.ControlURL) == "" {
		c.log.Debug("未配置配置中心地址，配置客户端不发起连接")
		return
	}
	c.govCli = gov.NewClient(gov.ClientConfig{
		BaseURL:      c.cfg.ControlURL,
		Token:        c.cfg.Token,
		InstanceID:   c.cfg.InstanceID,
		Service:      c.cfg.Service,
		PollInterval: c.cfg.PollInterval,
		SnapshotFile: c.cfg.SnapshotFile,
		OnApply:      c.ApplySnapshot,
		Logger:       c.log,
	})
	c.govCli.Start(ctx)
	// 首次拉取失败但本地快照存在时，Start 不会触发 OnApply，这里补一次。
	if snap := c.govCli.Snapshot(); snap != nil {
		c.ApplySnapshot(snap)
	}
}

// Reload 立即向配置中心拉一次全量并应用（忽略去重指纹）。
func (c *Client) Reload() error {
	if c == nil || c.govCli == nil {
		return nil
	}
	return c.govCli.Reload()
}

// ApplySnapshot 从治理快照中提取配置并应用。
//
// 只处理 config:<namespace> 分区；Scope 为空/global 的项对所有服务可见，
// service 项只对 Service 匹配的客户端可见。内容未变化时不触发回调，因此
// 重复喂同一份快照是幂等的。
func (c *Client) ApplySnapshot(snap *gov.Snapshot) {
	if c == nil || snap == nil {
		return
	}
	next := map[string]map[string]string{}
	for key, part := range snap.Parts {
		if !strings.HasPrefix(key, gov.PartConfigPrefix) {
			continue
		}
		ns := strings.TrimPrefix(key, gov.PartConfigPrefix)
		if ns == "" || !c.wantNamespace(ns) {
			continue
		}
		var payload gov.ConfigPayload
		if err := json.Unmarshal(part.Payload, &payload); err != nil {
			c.log.Warn("配置分区解析失败，忽略该命名空间",
				zap.String("namespace", ns), zap.Error(err))
			continue
		}
		vals := make(map[string]string, len(payload.Items))
		for k, it := range payload.Items {
			if c.visible(it) {
				vals[k] = it.Value
			}
		}
		next[ns] = vals
	}

	c.mu.Lock()
	old := c.values
	changed := map[string]map[string]string{}
	for ns, vals := range next {
		if !maps.Equal(old[ns], vals) {
			changed[ns] = vals
		}
	}
	for ns := range old {
		if _, ok := next[ns]; !ok {
			changed[ns] = map[string]string{}
		}
	}
	c.values = next
	callbacks := make([]ChangeFunc, 0, len(c.subs))
	for _, fn := range c.subs {
		callbacks = append(callbacks, fn)
	}
	c.mu.Unlock()

	// 回调放在锁外：回调里再读 Get/Values 不会自锁；命名空间变更顺序按字典序
	// 固定，便于日志与测试复现。
	names := make([]string, 0, len(changed))
	for ns := range changed {
		names = append(names, ns)
	}
	sort.Strings(names)
	for _, ns := range names {
		vals := cloneValues(changed[ns])
		for _, fn := range callbacks {
			fn(ns, cloneValues(vals))
		}
	}
}

func (c *Client) wantNamespace(ns string) bool {
	if c.onlyNS == nil {
		return true
	}
	_, ok := c.onlyNS[ns]
	return ok
}

func (c *Client) visible(it gov.ConfigItem) bool {
	switch it.Scope {
	case "", "global":
		return true
	case "service":
		return it.Service != "" && it.Service == c.cfg.Service
	default:
		return false
	}
}

// Get 读取一个配置值。
func (c *Client) Get(namespace, key string) (string, bool) {
	if c == nil {
		return "", false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	v, ok := c.values[namespace][key]
	return v, ok
}

// Value 读取配置值，不存在时返回 fallback。服务未接入配置中心时它等价于
// 永远返回 fallback，业务代码可以据此给出本地默认值而无需感知接入与否。
func (c *Client) Value(namespace, key, fallback string) string {
	if v, ok := c.Get(namespace, key); ok {
		return v
	}
	return fallback
}

// Values 返回命名空间下当前可见的全部配置（副本）。
func (c *Client) Values(namespace string) map[string]string {
	if c == nil {
		return map[string]string{}
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if vals, ok := c.values[namespace]; ok {
		return cloneValues(vals)
	}
	return map[string]string{}
}

// Namespaces 返回当前有配置的命名空间（排序后）。
func (c *Client) Namespaces() []string {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	out := make([]string, 0, len(c.values))
	for ns := range c.values {
		out = append(out, ns)
	}
	c.mu.RUnlock()
	sort.Strings(out)
	return out
}

// OnChange 订阅配置变更，返回注销函数（可重复调用）。
// 回调在应用快照的 goroutine 上同步执行，不要在里面做阻塞操作。
func (c *Client) OnChange(fn ChangeFunc) (cancel func()) {
	if c == nil || fn == nil {
		return func() {}
	}
	c.mu.Lock()
	if c.subs == nil {
		c.subs = map[int]ChangeFunc{}
	}
	c.nextSub++
	id := c.nextSub
	c.subs[id] = fn
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		delete(c.subs, id)
		c.mu.Unlock()
	}
}

func cloneValues(in map[string]string) map[string]string {
	if len(in) == 0 {
		return map[string]string{}
	}
	out := make(map[string]string, len(in))
	maps.Copy(out, in)
	return out
}
