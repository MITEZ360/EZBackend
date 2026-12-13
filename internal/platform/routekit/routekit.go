// Package routekit 把「路由 → 鉴权策略」从中间件参数提升为注册期声明。
//
// 为什么需要它：鉴权策略原本散落在 `g.GET(path, middleware.RequirePerm("x"), h)`
// 这样的调用里，中间件参数对框架不可见——装配完成后无法枚举"哪些接口受哪个
// 权限点保护"，也无法发现"某个接口忘了声明"。缺少这两项能力，后台就无法把
// 接口与 RBAC 权限点对齐，只能靠人工核对。
//
// 现在每条路由在注册时同时提交策略，框架得到一份完整的、可枚举的清单：
//
//   - 匿名（anon）：不登录也能访问，必须写明理由，且默认不允许后台改动；
//   - 公开（public）：内容类公开接口，默认匿名但允许后台改成需要身份；
//   - 登录即可（self）：只处理调用者本人，不参与 RBAC（如退出登录）；
//   - 权限点（perm）：登录 + 权限点，机器身份则由 API 密钥的 scope 充当；
//   - 仅密钥（api_key）：只接受 API 密钥，用于爬虫推送这类纯机器入口。
//
// 声明里的 Fixed 决定这个接口能不能在后台改鉴权方式。默认能改（业务要灵活），
// 只有三类写死：必须放开的登录入口、认证凭据维护、授权管理自身——前两类改了
// 会把人锁在门外，第三类改了等于把提权入口公开。
//
// 任何绕过本包直接注册在 /api/ 下的路由都会在装配末尾被 Audit 揪出来并阻断
// 启动——缺席即拒绝（fail-closed）。
package routekit

import (
	"fmt"
	"net/http"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
)

// 路由分组。分组决定挂载点与限流口径，不决定"要不要鉴权"——
// 鉴权由每条路由自己的策略决定，因此同一分组里可以混有匿名与权限点接口。
const (
	// GroupPublic 挂 /api/v1，默认面向未登录调用方（限流按 IP）。
	GroupPublic = "public"
	// GroupAuthed 挂 /api/v1，历史分组标识，保留用于审计与页面归类。
	GroupAuthed = "authed"
	// GroupOpen 挂 /api/open/v1，面向程序调用方（限流按密钥）。
	GroupOpen = "open"
)

// 鉴权方式。
const (
	// KindAnon 匿名可访问，必须给出理由；后台不可改。
	KindAnon = "anon"
	// KindPublic 匿名可访问，但允许后台收紧为需要身份。
	KindPublic = "public"
	// KindSelf 登录即可，仅处理本人数据，不参与 RBAC。
	KindSelf = "self"
	// KindPerm 登录 + 权限点（API 密钥则要求 scope 含该权限点）。
	KindPerm = "perm"
	// KindAPIKey 只接受 API 密钥，用户令牌一律拒绝。
	KindAPIKey = "api_key"
)

// Policy 是一条路由的鉴权声明。
type Policy struct {
	Kind string
	// Perm 权限点，Kind==KindPerm 或 KindAPIKey 时可用于二次校验。
	Perm string
	// Reason 匿名理由，Kind==KindAnon/KindPublic 时必填。
	Reason string
	// Fixed 为 true 表示后台不得修改这条路由的鉴权方式。
	Fixed bool
	// PublicWrite 表示这是「匿名可调但会写数据」的入口。
	//
	// 它不是鉴权档位（鉴权仍是 public/anon），而是限流等级：公开写入口是外部
	// 可以直接触达的攻击面（刷量、塞垃圾），必须走独立额度，不能只靠全站
	// 200rps 兜底。声明在这里而不是在中间件里维护路径表——后者漏一行就静默
	// 降级成全局限流，而且没有任何报错。
	PublicWrite bool
	// Group 是路由所属分组（public / authed / open），由注册表在登记时填充。
	// 同一档位在不同分组语义不同：开放的 self 只认密钥，没有用户会话。
	Group string
}

// Anon 声明"必须放开"的匿名接口，reason 说明原因（登录入口、支付回调等）。
//
// 这类接口在后台不可改成需要身份：把登录接口改成要权限点，等于全站没人能登录。
// 强制写理由不是为了好看——白名单是攻击面，每放开一条都要有人答得上
// "为什么它可以不登录"。理由会出现在路由管理页面，成为可审计的记录。
func Anon(reason string) Policy { return Policy{Kind: KindAnon, Reason: reason, Fixed: true} }

// Public 声明内容类公开接口：默认匿名，但允许后台改成需要身份或权限点。
//
// 与 Anon 的区别只在可变性。资讯、公告、商品这类公开内容适合用它——默认让
// 端侧不登录就能读，运营想收紧时不必改代码。
func Public(reason string) Policy { return Policy{Kind: KindPublic, Reason: reason} }

// PublicWrite 声明「匿名可调且会写数据」的公开入口（埋点上报、回调、匿名表单）。
//
// 与 Public 的区别不在鉴权而在限流：它进 SensitiveRateLimit 的独立额度，
// 不再占用全站配额。这类端点是刷量与塞垃圾的首选目标，全局限流对它形同虚设。
// 后台若把它改成要求密钥，仍按独立额度计——从严一侧，不会放宽。
func PublicWrite(reason string) Policy {
	p := Public(reason)
	p.PublicWrite = true
	return p
}

// Self 声明"登录即可"接口：只处理调用者本人，不设权限点，后台可改。
//
// 仅用于本人业务数据的自有视角（我的消息、我的订单、表单下拉）。这类接口
// 如果一上来就挂权限点，角色配置出错会出现"看不到自己的东西"。
func Self() Policy { return Policy{Kind: KindSelf} }

// SelfLocked 声明"登录即可"且后台不可改，用于认证与凭据维护。
//
// 改密、TOTP、在线会话、退出这类接口一旦要求权限点，权限配置出问题就会
// 变成"改不了密码、退不出去"，属于自伤配置，所以写死。
func SelfLocked() Policy { return Policy{Kind: KindSelf, Fixed: true} }

// Perm 声明受权限点控制的接口，后台可改。开放接口里同一个编码即密钥 scope。
func Perm(code string) Policy { return Policy{Kind: KindPerm, Perm: code} }

// PermLocked 声明受权限点控制且后台不可改，用于授权管理自身。
//
// 把 `system:role:assign` 改成匿名或登录即可，等于把"分配权限"的入口公开，
// 任何登录用户都能给自己提权。这类接口的"灵活性"只有攻击者受益。
func PermLocked(code string) Policy { return Policy{Kind: KindPerm, Perm: code, Fixed: true} }

// APIKey 声明只接受 API 密钥的接口（爬虫推送、机器对机器回调）。
// 用户令牌即使合法也会被拒绝，避免令牌泄露后能冒充数据管道。
func APIKey(code string) Policy { return Policy{Kind: KindAPIKey, Perm: code} }

// Route 是一条已声明路由的完整快照，供路由管理页面与启动审计使用。
type Route struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Group  string `json:"group"`
	Kind   string `json:"kind"`
	Perm   string `json:"perm,omitempty"`
	Reason string `json:"reason,omitempty"`
	// Fixed 为 true 时后台不允许修改鉴权方式。
	Fixed bool `json:"fixed"`
	// PublicWrite 标记公开写入口，限流按独立额度处理。
	PublicWrite bool   `json:"publicWrite,omitempty"`
	Module      string `json:"module"`
	// Handler 末级处理器名，如 List / Ingest，便于对照代码。
	Handler string `json:"handler,omitempty"`
}

// Registry 收集一次装配里声明过的全部路由。
//
// 每个 HTTP 引擎一个实例：测试里会反复建引擎，共享全局注册表会互相污染。
type Registry struct {
	mu     sync.RWMutex
	routes []Route
	index  map[string]int
	// byMethod 是给鉴权中间件用的两级索引，避免每次请求拼接字符串。
	byMethod map[string]map[string]Policy
	// publicWrite 是公开写入口的路径集合，限流中间件每请求查一次。
	publicWrite map[string]struct{}
}

// NewRegistry 创建注册表。
func NewRegistry() *Registry {
	return &Registry{
		index:       map[string]int{},
		byMethod:    map[string]map[string]Policy{},
		publicWrite: map[string]struct{}{},
	}
}

func keyOf(method, path string) string { return method + " " + path }

// has 判断某个方法与路径是否已声明。
func (r *Registry) has(method, path string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.index[keyOf(method, path)]
	return ok
}

// add 写入一条声明；重复声明同一方法与路径视为配置错误。
func (r *Registry) add(rt Route) {
	k := keyOf(rt.Method, rt.Path)
	r.mu.Lock()
	defer r.mu.Unlock()
	if i, ok := r.index[k]; ok {
		prev := r.routes[i]
		panic(fmt.Sprintf("routekit: 路由重复声明 %s（模块 %s 与 %s）", k, prev.Module, rt.Module))
	}
	r.index[k] = len(r.routes)
	r.routes = append(r.routes, rt)
	m := r.byMethod[rt.Method]
	if m == nil {
		m = map[string]Policy{}
		r.byMethod[rt.Method] = m
	}
	m[rt.Path] = Policy{Kind: rt.Kind, Perm: rt.Perm, Reason: rt.Reason, Fixed: rt.Fixed, PublicWrite: rt.PublicWrite, Group: rt.Group}
	if rt.PublicWrite {
		r.publicWrite[rt.Path] = struct{}{}
	}
}

// IsPublicWrite 判断某路径是否声明为公开写入口。
//
// 供限流中间件每请求查一次。用读锁而不是快照：路由在装配后不再变动，
// 但测试会并发建多个引擎，各自持有独立注册表。
func (r *Registry) IsPublicWrite(path string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.publicWrite[path]
	return ok
}

// Defaults 返回代码声明的策略索引（method → path → Policy），供鉴权中间件查默认值。
func (r *Registry) Defaults() map[string]map[string]Policy {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[string]map[string]Policy, len(r.byMethod))
	for m, paths := range r.byMethod {
		cp := make(map[string]Policy, len(paths))
		for p, pol := range paths {
			cp[p] = pol
		}
		out[m] = cp
	}
	return out
}

// Snapshot 返回全部声明，按路径与方法排序。
func (r *Registry) Snapshot() []Route {
	r.mu.RLock()
	out := make([]Route, len(r.routes))
	copy(out, r.routes)
	r.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Method < out[j].Method
	})
	return out
}

// Lookup 按方法与完整路径查声明，供覆盖校验使用。
func (r *Registry) Lookup(method, path string) (Route, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	i, ok := r.index[keyOf(method, path)]
	if !ok {
		return Route{}, false
	}
	return r.routes[i], true
}

// Stats 统计各鉴权方式的路由数量，用于启动日志与管理端概览。
func (r *Registry) Stats() map[string]int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := map[string]int{KindAnon: 0, KindPublic: 0, KindSelf: 0, KindPerm: 0, KindAPIKey: 0}
	for _, rt := range r.routes {
		out[rt.Kind]++
	}
	return out
}

// Audit 比对引擎里实际挂载的路由与声明清单，返回未声明就被挂到 /api/ 下的路由。
//
// 网关形态只挂一条 /api/*path 转发，不参与本检查（由调用方跳过）。
func (r *Registry) Audit(routes []gin.RouteInfo) []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var missing []string
	for _, ri := range routes {
		if !strings.HasPrefix(ri.Path, "/api/") {
			continue
		}
		// 网关形态只挂一条 /api/*path 转发，本身不做业务鉴权。
		if strings.Contains(ri.Path, "*") {
			continue
		}
		if _, ok := r.index[keyOf(ri.Method, ri.Path)]; ok {
			continue
		}
		missing = append(missing, ri.Method+" "+ri.Path)
	}
	sort.Strings(missing)
	return missing
}

// Router 是带策略声明的路由组，模块只能用它的方法注册业务接口。
type Router struct {
	g      *gin.RouterGroup
	reg    *Registry
	group  string
	module string
}

// NewRouter 包装一个 gin 分组。由框架在挂载时调用，模块不自行构造。
func NewRouter(g *gin.RouterGroup, reg *Registry, group, module string) *Router {
	return &Router{g: g, reg: reg, group: group, module: module}
}

// Group 返回所属分组标识，供模块在极少见的分支里判断挂载环境。
func (r *Router) Group() string { return r.group }

// GET 注册 GET 路由。
func (r *Router) GET(path string, pol Policy, h ...gin.HandlerFunc) {
	r.use(http.MethodGet, path, pol, h)
}

// POST 注册 POST 路由。
func (r *Router) POST(path string, pol Policy, h ...gin.HandlerFunc) {
	r.use(http.MethodPost, path, pol, h)
}

// PUT 注册 PUT 路由。
func (r *Router) PUT(path string, pol Policy, h ...gin.HandlerFunc) {
	r.use(http.MethodPut, path, pol, h)
}

// PATCH 注册 PATCH 路由。
func (r *Router) PATCH(path string, pol Policy, h ...gin.HandlerFunc) {
	r.use(http.MethodPatch, path, pol, h)
}

// DELETE 注册 DELETE 路由。
func (r *Router) DELETE(path string, pol Policy, h ...gin.HandlerFunc) {
	r.use(http.MethodDelete, path, pol, h)
}

func (r *Router) use(method, path string, pol Policy, h []gin.HandlerFunc) {
	if len(h) == 0 {
		panic(fmt.Sprintf("routekit: %s %s 没有处理器（模块 %s）", method, path, r.module))
	}
	if err := r.check(pol, path); err != nil {
		panic("routekit: " + err.Error())
	}
	// 注册表按带前缀的完整路径记账，与 gin 上报的路径同一口径，审计才能对齐。
	full := r.g.BasePath() + path
	if r.reg.has(method, full) {
		panic(fmt.Sprintf("routekit: 路由重复声明 %s %s（模块 %s）", method, full, r.module))
	}
	// 鉴权不再作为处理器挂进链路：所有请求先过统一的 AuthGate，由它按
	// 「覆盖 ?? 代码默认」解析当前策略，再决定要不要身份、要哪个权限点。
	// 这样后台改了档位可以立刻生效，不必重建引擎。
	pol.Group = r.group
	r.g.Handle(method, path, h...)
	r.reg.add(Route{
		Method: method, Path: full, Group: r.group, Kind: pol.Kind,
		Perm: pol.Perm, Reason: pol.Reason, Fixed: pol.Fixed, PublicWrite: pol.PublicWrite, Module: r.module,
		Handler: handlerName(h[len(h)-1]),
	})
}

// check 校验策略与分组的搭配。写错就 panic：装配期报错远好过上线后才发现
// 某个接口其实一直没被保护。
func (r *Router) check(pol Policy, path string) error {
	switch pol.Kind {
	case KindAnon:
		// 锁死匿名只用于"必须放开"的入口，只能出现在公开分组。
		if r.group != GroupPublic {
			return fmt.Errorf("%s 声明为强制匿名，只能挂在公开分组（当前 %s）", path, r.group)
		}
		if strings.TrimSpace(pol.Reason) == "" {
			return fmt.Errorf("%s 声明为匿名接口但没写理由", path)
		}
	case KindPublic:
		// 公开接口允许出现在开放分组：内容类接口默认匿名可读，
		// 管理员可以随时在后台改成要求密钥。
		if strings.TrimSpace(pol.Reason) == "" {
			return fmt.Errorf("%s 声明为公开接口但没写理由（用 routekit.Public 的第一参数）", path)
		}
	case KindSelf:
		if r.group != GroupAuthed && r.group != GroupOpen {
			return fmt.Errorf("%s 声明为登录即可，只能挂在登录后或开放分组（当前 %s）", path, r.group)
		}
	case KindPerm:
		if strings.TrimSpace(pol.Perm) == "" {
			return fmt.Errorf("%s 声明为权限点接口但权限点为空", path)
		}
		if r.group == GroupPublic {
			return fmt.Errorf("%s 在公开分组里不能要求权限点（没有登录态可判）", path)
		}
	case KindAPIKey:
		if strings.TrimSpace(pol.Perm) == "" {
			return fmt.Errorf("%s 声明为仅密钥接口但没写 scope", path)
		}
		if r.group != GroupOpen {
			return fmt.Errorf("%s 声明为仅密钥接口，只能挂在开放分组（当前 %s）", path, r.group)
		}
	default:
		return fmt.Errorf("%s 的鉴权策略未声明（用 routekit.Anon/Public/Self/Perm/APIKey 之一）", path)
	}
	// 公开写入口不能要求身份，否则它就不是「公开」了，独立额度的意义也不存在。
	if pol.PublicWrite && pol.Kind != KindPublic && pol.Kind != KindAnon {
		return fmt.Errorf("%s 声明为公开写入口，只能配 Public/PublicWrite（按 IP 限流，没有登录态）", path)
	}
	return nil
}

// handlerName 取末级处理器的函数名，去掉包路径与编译后缀。
func handlerName(h gin.HandlerFunc) string {
	if h == nil {
		return ""
	}
	fn := runtime.FuncForPC(reflect.ValueOf(h).Pointer())
	if fn == nil {
		return ""
	}
	name := fn.Name()
	if i := strings.LastIndex(name, "."); i >= 0 {
		name = name[i+1:]
	}
	if i := strings.Index(name, "-"); i >= 0 {
		name = name[:i]
	}
	return name
}
