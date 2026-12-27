package modulekit

import (
	"context"
	"fmt"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/authn"
	"github.com/MITEZ360/tenon/internal/platform/authz"
	"github.com/MITEZ360/tenon/internal/platform/cache"
	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/internal/platform/mailer"
	"github.com/MITEZ360/tenon/internal/platform/migrate"
	"github.com/MITEZ360/tenon/internal/platform/notify"
	"github.com/MITEZ360/tenon/internal/platform/routekit"
	"github.com/MITEZ360/tenon/internal/platform/storage"
	"github.com/MITEZ360/tenon/pkg/event"
	"github.com/MITEZ360/tenon/pkg/gov"
)

// 下面几个接口是模块之间传递能力的最小契约。定义在这里而不是各自包内，
// 是为了让提供方的实现类型无需导入消费方，两边结构匹配即可。
type (
	// Auditor 接收操作日志，由审计模块实现。
	Auditor interface {
		Push(entry *model.OperationLog)
	}
	// Publisher 是事件总线的最小接口（*event.Bus 直接满足）。
	Publisher interface {
		Publish(ctx context.Context, topic string, data any)
	}
	// SessionValidator 校验登录会话是否仍然有效，由认证模块实现。
	SessionValidator interface {
		ValidateSession(ctx context.Context, sid, uid string) (bool, error)
	}
	// SnapshotHub 是治理快照订阅入口（bootstrap 提供）：模块注册回调并拿到
	// 注销函数，快照更新时由框架回调。只在非网关形态存在。
	SnapshotHub interface {
		Subscribe(fn func(*gov.Snapshot)) (cancel func())
	}
	// ConfigClient 是配置中心客户端能力（configclient 模块提供）。
	// 独立运行（未接入配置中心）时实现返回空值，调用方应给默认值。
	ConfigClient interface {
		Get(namespace, key string) (string, bool)
		Value(namespace, key, fallback string) string
		Values(namespace string) map[string]string
		Namespaces() []string
		OnChange(fn func(namespace string, values map[string]string)) (cancel func())
	}
)

// Route 是已注册路由的快照，供监控与路由管理页面展示。
type Route struct {
	Method string
	Path   string
	Name   string
}

// JobFunc 是定时任务的实现签名。
type JobFunc func(ctx context.Context, params map[string]any) (string, error)

// Context 是模块装配期拿到的全部依赖。
//
// 它是"能力的集合"而不是"容器的集合"：模块只能通过 Lookup 拿到自己声明
// 依赖的服务，其余一律走这里给出的平台能力。这样模块之间不会互相 import，
// 也不会出现 A 依赖 B 的 Service 却由框架硬塞的局面。
type Context struct {
	// ---- 平台能力 ----
	DB        *gorm.DB
	Cache     cache.Cache
	Limiter   cache.Limiter
	Config    *config.Config
	Log       *zap.Logger
	Events    *event.Bus
	Notify    *notify.Bus
	Storage   *storage.Manager
	Mailer    mailer.Mailer
	JWT       *authn.Manager
	Captcha   *authn.Captcha
	Authz     *authz.Loader
	Migration *migrate.Runner
	// MigrationMode 当前迁移模式：versioned / auto / off。
	MigrationMode string
	// Instance 本实例标识，集群注册与日志排查使用。
	Instance string
	// Modules 本次启动实际启用的模块（含常驻模块与自动补齐的依赖），顺序与
	// 装配顺序一致。与"编译期模块集"不是一回事：全量二进制也可以用
	// modules.enabled 裁掉一部分，前端必须按这里的集合决定显示与调用。
	Modules []string
	// Product 发行版代码（如 tenon-base），与前端产物清单里的 product 同源。
	Product string
	// Routes 返回已注册路由的快照，装配完成后才可调用。
	Routes func() []Route
	// Policy 返回每条路由的鉴权声明，装配完成后才可调用。路由管理页据此
	// 展示"这条接口受哪个权限点保护"，不再依赖定时维护的目录文件。
	Policy func() []routekit.Route
	// Resolver 是「代码默认 + 后台覆盖」的策略解析器。模块只能读它，
	// 覆盖写库由 routemanage 模块自己负责，平台层不反向依赖任何模块。
	Resolver *routekit.Resolver
	// Restart 请求进程原地重启；集群与监控模块使用。
	Restart func()
	// Sessions 由认证模块在 Setup 中赋值，供鉴权中间件校验会话。
	Sessions SessionValidator
	// Auditor 由审计模块在 Setup 中赋值，供审计中间件记录写操作。
	Auditor Auditor

	// ---- 装配收集 ----
	public []RouteGroup
	authed []RouteGroup
	open   []RouteGroup
	// internal 是挂在 /internal 下的内部接口（不走 /api 鉴权策略，由内部令牌保护）。
	internal []func(*gin.RouterGroup)
	// module 当前正在装配的模块名，由框架在 Setup 前置位，用于给路由打来源标记。
	module string
	jobs   map[string]JobFunc
	svcs   map[Token]any
	// providers 记录每个服务由哪个模块提供，needs 记录谁在装配期要了它。
	// 两者成对出现，装配末尾由 AuditDeps 交叉验证：要的一方必须在自己的
	// 依赖闭包里包含给的一方。数据的提供方为空时（平台提供）跳过校验。
	providers map[Token]string
	needs     []need
	after     []func(*Context) error
	sink      func(handler string, fn JobFunc)
	starts    []func(context.Context) error
	stops     []func()
}

// need 是一次装配期的服务索取。
type need struct {
	Consumer string
	Token    Token
	// Optional 为真表示「有就用、没有也能跑」。此时只在提供方存在但不在
	// 消费方依赖闭包里时报错；没人提供不算错误。
	Optional bool
}

// NewContext 创建装配上下文。由框架调用，模块只读不建。
func NewContext(base Context) *Context {
	c := base
	c.jobs = map[string]JobFunc{}
	c.svcs = map[Token]any{}
	c.providers = map[Token]string{}
	return &c
}

// RouteGroup 是一组待挂载的路由，连同声明它的模块名。
type RouteGroup struct {
	Module string
	Fn     func(*routekit.Router)
}

// SetModule 由框架在调用模块 Setup 之前设置，模块不应调用。
func (c *Context) SetModule(name string) { c.module = name }

// Public 注册无需登录的接口，挂在 /api/v1 下，按 IP 限流。
// 每条路由必须用 routekit.Anon 说明为什么可以匿名。
func (c *Context) Public(fn func(*routekit.Router)) { c.public = append(c.public, c.bind(fn)) }

// Authed 注册登录后接口，挂在 /api/v1 下，带认证、限流与审计。
// 每条路由必须声明 routekit.Perm（权限点）或 routekit.Self（登录即可）。
func (c *Context) Authed(fn func(*routekit.Router)) { c.authed = append(c.authed, c.bind(fn)) }

// Open 注册程序调用接口，挂在 /api/open/v1 下，用 API 密钥认证。
// 策略写 routekit.Perm，编码即密钥所需的 scope。
func (c *Context) Open(fn func(*routekit.Router)) { c.open = append(c.open, c.bind(fn)) }

// Internal 注册进程间内部接口，挂在 /internal/gov 下，由内部令牌（X-Internal-Token）
// 统一保护；不受 routekit 鉴权策略管理，网关也不得转发 /internal/ 请求。
func (c *Context) Internal(fn func(*gin.RouterGroup)) { c.internal = append(c.internal, fn) }

// InternalRoutes 返回模块声明的内部接口挂载函数，供路由装配使用。
func (c *Context) InternalRoutes() []func(*gin.RouterGroup) { return c.internal }

func (c *Context) bind(fn func(*routekit.Router)) RouteGroup {
	return RouteGroup{Module: c.module, Fn: fn}
}

// Job 注册任务实现。handler 必须与 Spec.Jobs 里声明的 Handler 同名。
func (c *Context) Job(handler string, fn JobFunc) {
	if c.jobs == nil {
		c.jobs = map[string]JobFunc{}
	}
	c.jobs[handler] = fn
}

// After 注册"全部模块装配完成后"的回调，用于跨模块依赖注入。
//
// 模块之间的构造顺序由依赖图决定，但依赖方向不总是一致的（例如用户模块
// 需要会员模块的补齐能力，会员模块又依赖用户表）。与其让框架维护一张
// 双向依赖图，不如让消费方在装配结束后再取一次。
func (c *Context) After(fn func(*Context) error) { c.after = append(c.after, fn) }

// OnJobSink 由调度模块调用：拿到"把任务实现挂到调度器"的出口。
// 各模块用 Job 注册实现，框架在装配结束后统一灌给调度器。
func (c *Context) OnJobSink(fn func(handler string, impl JobFunc)) { c.sink = fn }

// OnStart 注册进程启动后的回调，按注册顺序执行。用于调度器、心跳循环这类
// 需要后台 goroutine 的模块；模块被裁掉时回调自然不存在。
func (c *Context) OnStart(fn func(context.Context) error) { c.starts = append(c.starts, fn) }

// OnStop 注册停机回调，按注册的逆序执行（后启动的先停）。
func (c *Context) OnStop(fn func()) { c.stops = append(c.stops, fn) }

// Provide 向其它模块供给一个服务实例。令牌用 contracts.go 导出的常量。
//
// 提供方模块会被记下来，供 AuditDeps 校验消费方是否声明了依赖。
// 框架自身也可以 Provide（此时 module 为空，表示平台提供，不参与依赖校验）。
func (c *Context) Provide(t Token, svc any) {
	if c.svcs == nil {
		c.svcs = make(map[Token]any, 8)
	}
	c.svcs[t] = svc
	if c.providers == nil {
		c.providers = make(map[Token]string, 8)
	}
	c.providers[t] = c.module
}

// Lookup 取出由其它模块供给的服务；不存在返回 nil。
// 消费方应做类型断言并在失败时给出明确错误，而不是直接 panic。
// 只有「可选依赖」才用 Lookup，硬依赖一律用 Need。
func (c *Context) Lookup(t Token) any { return c.svcs[t] }

// Need 取出服务并断言为 T；缺失或类型不符时返回错误，附上模块名便于定位。
//
// 每次索取都会被记录下来：装配末尾 AuditDeps 会核对"给的一方"是否在
// "要的一方"的依赖闭包里。漏写 DependsOn 这类错误因此变成启动失败，
// 而不是在某个切换发行版的场景下悄悄拿到 nil。
func Need[T any](c *Context, t Token) (T, error) {
	var zero T
	c.record(t, false)
	v := c.Lookup(t)
	if v == nil {
		return zero, fmt.Errorf("依赖的服务 %q 未提供（检查依赖模块是否已导入并启用）", t)
	}
	val, ok := v.(T)
	if !ok {
		return zero, fmt.Errorf("服务 %q 类型不符: %T", t, v)
	}
	return val, nil
}

// Optional 取出可选依赖：存在则返回实例与 true，缺失返回 false 而不报错。
//
// 用法固定为一个分支：
//
//	if n, ok := modulekit.Optional[modulekit.Notifier](c, modulekit.TokenNotify); ok { ... }
//
// 与 Need 的区别只在「没人提供」是否算错。提供方存在但消费方没声明依赖，
// 仍然会被 AuditDeps 拦下——可选不等于可以绕过依赖声明。
func Optional[T any](c *Context, t Token) (T, bool) {
	c.record(t, true)
	val, ok := c.Lookup(t).(T)
	return val, ok
}

// record 登记一次索取。needs 为 nil 说明不是装配期（或 Context 未初始化），跳过。
func (c *Context) record(t Token, optional bool) {
	if c.needs == nil {
		c.needs = make([]need, 0, 8)
	}
	c.needs = append(c.needs, need{Consumer: c.module, Token: t, Optional: optional})
}

// AuditDeps 校验装配期的服务索取与模块依赖声明是否一致，返回所有问题。
//
// 三件事：索取的服务没人提供、提供方模块不在本产品内、提供方不在消费方的
// 依赖闭包里。三者任一成立，这个组合在产品裁剪后就会运行期炸，因此必须
// 在启动时阻断。可选索取（Optional）在「没人提供」时不算问题。
func (c *Context) AuditDeps() []string {
	var problems []string
	for _, n := range c.needs {
		if n.Consumer == "" {
			continue
		}
		provider, ok := c.providers[n.Token]
		if !ok {
			if n.Optional {
				continue
			}
			problems = append(problems, fmt.Sprintf(
				"模块 %s 索取了服务 %q，但没有任何模块提供它", n.Consumer, n.Token))
			continue
		}
		// 平台提供的服务（provider 为空）不参与依赖校验。
		if provider == "" || provider == n.Consumer {
			continue
		}
		if !dependsOn(n.Consumer, provider) {
			problems = append(problems, fmt.Sprintf(
				"模块 %s 使用了 %s 提供的服务 %q，但 %s 的 DependsOn 没有包含 %s",
				n.Consumer, provider, n.Token, n.Consumer, provider))
		}
	}
	return problems
}

// dependsOn 判断 consumer 的依赖闭包里是否包含 target。
func dependsOn(consumer, target string) bool {
	seen := map[string]bool{}
	var walk func(string) bool
	walk = func(name string) bool {
		if name == target {
			return true
		}
		if seen[name] {
			return false
		}
		seen[name] = true
		spec, ok := Find(name)
		if !ok {
			return false
		}
		for _, dep := range spec.DependsOn {
			if walk(dep) {
				return true
			}
		}
		return false
	}
	return walk(consumer)
}

// PublicRoutes / AuthedRoutes / OpenRoutes 供框架挂载，模块不应调用。
func (c *Context) PublicRoutes() []RouteGroup { return c.public }
func (c *Context) AuthedRoutes() []RouteGroup { return c.authed }
func (c *Context) OpenRoutes() []RouteGroup   { return c.open }

// RunAfter 依次执行装配完成回调，供框架调用。
func (c *Context) RunAfter() error {
	for _, fn := range c.after {
		if err := fn(c); err != nil {
			return err
		}
	}
	return nil
}

// FlushJobs 把收集到的任务实现交给调度模块，供框架调用。
func (c *Context) FlushJobs() {
	if c.sink == nil {
		return
	}
	for handler, fn := range c.jobs {
		c.sink(handler, fn)
	}
}

// Start 依次执行启动回调，返回第一个错误但继续启动其余模块。
// 单模块启动失败只告警不阻断：例如调度器起不来，HTTP 服务仍应可用。
func (c *Context) Start(ctx context.Context) []error {
	var errs []error
	for _, fn := range c.starts {
		if err := fn(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}

// Stop 逆序执行停机回调。
func (c *Context) Stop() {
	for i := len(c.stops) - 1; i >= 0; i-- {
		c.stops[i]()
	}
}

// JobImpls 供框架注册任务实现，模块不应调用。
func (c *Context) JobImpls() map[string]JobFunc { return c.jobs }
