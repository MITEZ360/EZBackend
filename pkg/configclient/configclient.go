// Package configclient 是配置中心客户端 SDK。
//
// 配置中心把业务配置按命名空间发布到治理快照的 config:<namespace> 分区；
// 按环境覆盖的项在 config:<namespace>@<env> 分区，客户端按自身 Env 叠加在
// 基础层之上。这个包负责把分区解码、按名称空间与环境、作用域过滤成调用方能
// 看的键值表，并在内容变化时通知订阅者。它不依赖 Tenon 运行时，任何 Go 服务
// 都可以直接用：
//
//	cli := configclient.New(configclient.Config{
//	    ControlURL: "http://127.0.0.1:9020",
//	    Token:      os.Getenv("TENON_INTERNAL_TOKEN"),
//	    Service:    "tenon-core",
//	    Env:        "prod",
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

// RuntimeNamespace 是配置中心里约定的共享运行参数覆盖命名空间。
//
// 项键名对应运行参数白名单（如 log.level），对所有项目生效；单个项目要
// 配置不同值时使用 ServiceRuntimeNamespace(服务名) 返回的专属命名空间。
// 业务配置可以继续按业务自定义命名空间存放，互不干扰。
const RuntimeNamespace = "runtime"

// ServiceRuntimeNamespace 返回项目专属运行参数覆盖命名空间（<service>.runtime）。
func ServiceRuntimeNamespace(service string) string {
	service = strings.TrimSpace(service)
	if service == "" {
		return ""
	}
	return service + ".runtime"
}

// Config 是客户端参数。
//
// 只需 Service/Env/Namespaces 与（独立接入时的）ControlURL/Token。其它字段
// 留空时使用 gov 客户端的默认行为：5s 轮询、无本地缓存文件。
type Config struct {
	// Service 用于匹配 scope=service 的配置项；留空只接收 global 配置。
	Service string
	// Env 是客户端所在环境（对齐部署的 app.env，如 dev / test / prod）。
	// 每个命名空间的基础层（所有环境共享）之上叠加该环境的覆盖项，同键覆盖。
	// 留空时只读基础层，兼容未按环境区分的旧接入。
	Env string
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
	cfg.Env = strings.ToLower(strings.TrimSpace(cfg.Env))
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
// 只处理配置分区（config:<namespace> 是基础层，config:<namespace>@<env> 是环境
// 覆盖层）。客户端只接收基础层与自身 Env 对应的一层，同键环境覆盖层优先；
// 其它环境的覆盖层直接忽略。Scope 为空/global 的项对所有服务可见，service 项
// 只对 Service 匹配的客户端可见。内容未变化时不触发回调，重复喂同一份快照
// 是幂等的。
func (c *Client) ApplySnapshot(snap *gov.Snapshot) {
	if c == nil || snap == nil {
		return
	}
	type layers struct {
		base map[string]string
		env  map[string]string
	}
	byNS := map[string]*layers{}
	for key, part := range snap.Parts {
		ns, env, ok := gov.ParseConfigPart(key)
		if !ok || !c.wantNamespace(ns) {
			continue
		}
		if env != "" && env != c.cfg.Env {
			continue
		}
		var payload gov.ConfigPayload
		if err := json.Unmarshal(part.Payload, &payload); err != nil {
			c.log.Warn("配置分区解析失败，忽略该命名空间",
				zap.String("namespace", ns), zap.String("env", env), zap.Error(err))
			continue
		}
		vals := make(map[string]string, len(payload.Items))
		for k, it := range payload.Items {
			if c.visible(it) {
				vals[k] = it.Value
			}
		}
		l := byNS[ns]
		if l == nil {
			l = &layers{}
			byNS[ns] = l
		}
		if env == "" {
			l.base = vals
		} else {
			l.env = vals
		}
	}
	next := make(map[string]map[string]string, len(byNS))
	for ns, l := range byNS {
		merged := cloneValues(l.base)
		for k, v := range l.env {
			merged[k] = v
		}
		next[ns] = merged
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
