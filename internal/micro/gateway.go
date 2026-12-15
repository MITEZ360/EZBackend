// Package micro 提供微服务形态下的网关能力：按前缀路由、服务发现寻址、失败重试与熔断。
package micro

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/pkg/discovery"
	"github.com/MITEZ360/tenon/pkg/errs"
	"github.com/MITEZ360/tenon/pkg/gov"
	"github.com/MITEZ360/tenon/pkg/response"
)

// Route 是一条编译后的转发规则。
type Route struct {
	Host    string
	Prefix  string
	Service string
	Targets []string
	Strip   bool
}

// routeTable 是数据面的路由视图，整体原子替换。
type routeTable struct {
	matcher  *gov.CompiledRoutes
	services map[string][]gov.Instance
}

// staticState 是配置文件提供的兜底视图：路由、注册表、重试与超时。
// 治理快照未就位时使用；配置热更新通过整体替换该指针生效，读路径无锁。
type staticState struct {
	routes    []*Route
	registry  discovery.Registry
	retries   int
	timeout   time.Duration
	transport *http.Transport
}

// Gateway 是 API 网关。
//
// 路由有两个来源：治理面下发的快照（优先）与启动时读取的配置文件（兜底）。
// 两者都编译成同一套执行结构，请求路径上没有分支判断。
type Gateway struct {
	state    atomic.Pointer[staticState]
	balancer *discovery.Balancer
	govBal   *gov.Balancer
	log      *zap.Logger
	token    string
	caller   string
	table    atomic.Pointer[routeTable]
}

// New 根据配置构建网关。
//
// 允许 micro.routes 为空：纯治理模式（gov.enabled）下路由全部来自控制面快照，
// 静态规则只是冷启动兜底。是否"两样都没有"属于配置错误，由装配层判断——
// 网关本身不该知道治理订阅的存在。
func New(cfg config.Micro, registry discovery.Registry, internalToken, caller string, log *zap.Logger) (*Gateway, error) {
	if log == nil {
		log = zap.NewNop()
	}
	st, err := buildStaticState(cfg, registry)
	if err != nil {
		return nil, err
	}
	g := &Gateway{
		balancer: discovery.NewBalancer(5 * time.Second),
		govBal:   gov.NewBalancer(5 * time.Second),
		log:      log,
		token:    internalToken,
		caller:   caller,
	}
	g.state.Store(st)
	return g, nil
}

// buildStaticState 校验并编译静态配置；失败时保留调用方原有状态。
func buildStaticState(cfg config.Micro, registry discovery.Registry) (*staticState, error) {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	retries := cfg.Retries
	if retries < 0 {
		retries = 0
	}
	routes, err := compileRoutes(cfg.Routes)
	if err != nil {
		return nil, err
	}
	return &staticState{
		routes:    routes,
		registry:  registry,
		retries:   retries,
		timeout:   timeout,
		transport: newProxyTransport(timeout),
	}, nil
}

func newProxyTransport(timeout time.Duration) *http.Transport {
	return &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		MaxIdleConns:          512,
		MaxIdleConnsPerHost:   64,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ExpectContinueTimeout: time.Second,
		ResponseHeaderTimeout: timeout,
	}
}

func compileRoutes(cfgRoutes []config.ProxyRoute) ([]*Route, error) {
	routes := make([]*Route, 0, len(cfgRoutes))
	seen := make(map[string]bool)
	for _, r := range cfgRoutes {
		p := strings.TrimSpace(r.Prefix)
		if p == "" {
			return nil, errors.New("micro.routes.prefix 不能为空")
		}
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		host, err := gov.NormalizeHost(r.Host)
		if err != nil {
			return nil, fmt.Errorf("micro.routes.host 非法: %w", err)
		}
		key := host + "|" + p
		if seen[key] {
			return nil, fmt.Errorf("micro.routes 存在重复主机与前缀: %s", key)
		}
		seen[key] = true
		svc := strings.TrimSpace(r.Service)
		if svc == "" && len(r.Targets) == 0 {
			return nil, fmt.Errorf("转发规则 %s 必须指定 service 或 targets", p)
		}
		routes = append(routes, &Route{Host: host, Prefix: p, Service: svc, Targets: r.Targets, Strip: r.Strip})
	}
	sort.SliceStable(routes, func(i, j int) bool {
		if len(routes[i].Prefix) != len(routes[j].Prefix) {
			return len(routes[i].Prefix) > len(routes[j].Prefix)
		}
		// 同前缀时带 Host 条件的规则优先于不限主机的兜底规则。
		return routes[i].Host != "" && routes[j].Host == ""
	})
	return routes, nil
}

// Reload 用新的配置与注册表替换静态路由、超时与重试。
//
// 构造新状态成功后才交换指针，失败时旧路由继续生效；调用方负责关闭传入的
// registry（失败时网关不会接管它）。旧的注册表在交换后自动关闭。
func (g *Gateway) Reload(cfg config.Micro, registry discovery.Registry) error {
	st, err := buildStaticState(cfg, registry)
	if err != nil {
		return err
	}
	old := g.state.Swap(st)
	if old != nil && old.registry != nil && old.registry != registry {
		_ = old.registry.Close()
	}
	g.log.Info("网关静态配置已重新加载",
		zap.Int("routes", len(st.routes)), zap.Duration("timeout", st.timeout), zap.Int("retries", st.retries))
	return nil
}

// Close 关闭当前注册表。
func (g *Gateway) Close() {
	if st := g.state.Load(); st != nil && st.registry != nil {
		_ = st.registry.Close()
	}
}

// Routes 返回已注册的转发规则描述，用于启动日志与监控展示。
func (g *Gateway) Routes() []string {
	st := g.state.Load()
	if st == nil {
		return nil
	}
	out := make([]string, 0, len(st.routes))
	for _, r := range st.routes {
		if r.Host != "" {
			out = append(out, r.Host+" "+r.Prefix+" -> "+r.Service)
		} else {
			out = append(out, r.Prefix+" -> "+r.Service)
		}
	}
	return out
}

// Handler 返回网关主处理函数。
//
// 一旦治理快照就位，路由**只**以快照为准：没命中就是 404，不再回落到
// 配置文件。否则配置文件里的 /api/v1 兜底会把所有路径都接走，动态路由
// 永远无法下线一条规则，灰度也会被兜底绕过。
// 快照未就绪时（首次启动、控制面不可用且无本地快照）才用配置文件路由。
func (g *Gateway) Handler() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !g.TryServe(c) {
			response.Fail(c, errs.NotFound("接口不存在"))
		}
	}
}

// TryServe 尝试按当前路由视图转发请求，没有命中任何规则时返回 false 且不写响应。
//
// 网关形态下非 /api 路径由引擎的 NoRoute 进入这里：命中 Host/路径规则的
// 项目整站（页面、静态资源、API）原样转发给后端，未命中时由调用方回落到
// 网关自带的控制台资源。
func (g *Gateway) TryServe(c *gin.Context) bool {
	st := g.state.Load()
	// 判据是"快照是否就位"，不是"快照里有没有规则"：空路由表意味着运维把规则全部下线，必须以 404 表达出来，
	// 而不是悄悄回落到配置文件继续转发。
	if tbl := g.table.Load(); tbl != nil {
		rt := tbl.matcher.Match(c.Request.Method, c.Request.Host, c.Request.URL.Path, c.Request.Header, c.Request.URL.Query())
		if rt == nil {
			return false
		}
		g.serveGov(c, tbl, rt, st.transport)
		return true
	}
	if st == nil {
		return false
	}
	rt := matchRoute(st.routes, c.Request.Host, c.Request.URL.Path)
	if rt == nil {
		return false
	}
	g.serve(c, st, rt)
	return true
}

// ApplySnapshot 用新快照原子替换路由视图。
//
// 解码与编译在切换前完成：任何一步失败都保留旧视图，网关继续按旧规则转发。
func (g *Gateway) ApplySnapshot(snap *gov.Snapshot) error {
	if snap == nil {
		return nil
	}
	rp, ok := snap.Routes()
	if !ok {
		return errors.New("快照缺少路由分区")
	}
	reg, _ := snap.Registry()
	next := &routeTable{
		matcher:  gov.Compile(rp.Routes),
		services: make(map[string][]gov.Instance, len(reg.Services)),
	}
	for name, svc := range reg.Services {
		next.services[name] = svc.Instances
	}
	g.table.Store(next)
	g.log.Info("治理快照已应用到网关",
		zap.Int64("globalRev", snap.GlobalRev),
		zap.Int("routes", next.matcher.Len()),
		zap.Int("services", len(next.services)))
	return nil
}

// serveGov 按快照规则转发；重试只在响应未写出时进行。
func (g *Gateway) serveGov(c *gin.Context, tbl *routeTable, rt *gov.Route, transport http.RoundTripper) {
	list := g.candidates(rt, tbl.services[rt.Service])
	if len(list) == 0 {
		response.Fail(c, errs.Unavailable("服务 "+rt.Service+" 无可用实例"))
		return
	}

	if rt.TimeoutMs > 0 {
		ctx, cancel := context.WithTimeout(c.Request.Context(), time.Duration(rt.TimeoutMs)*time.Millisecond)
		defer cancel()
		c.Request = c.Request.WithContext(ctx)
	}

	retries := retriesFor(c.Request, rt.Retries)

	var lastErr error
	for attempt := 0; attempt <= retries; attempt++ {
		ins, ok := g.govBal.Pick(rt.Service, list, "")
		if !ok {
			response.Fail(c, errs.Unavailable("服务 "+rt.Service+" 无可用实例"))
			return
		}
		failed := false
		proxy := g.newProxyFor(rt, ins.Addr, transport)
		proxy.ErrorHandler = func(_ http.ResponseWriter, _ *http.Request, e error) {
			failed = true
			lastErr = e
		}
		proxy.ServeHTTP(c.Writer, c.Request)
		if !failed {
			g.govBal.Success(ins.ID)
			return
		}
		g.govBal.Fail(ins.ID)
		if c.Writer.Written() {
			break
		}
		if attempt < retries {
			g.log.Warn("网关转发失败，准备重试",
				zap.String("route", rt.Name), zap.String("target", ins.Addr),
				zap.Int("attempt", attempt+1), zap.Error(lastErr))
		}
	}
	msg := "网关转发失败"
	if lastErr != nil {
		msg += ": " + lastErr.Error()
	}
	response.Fail(c, errs.Unavailable(msg))
}

func (g *Gateway) newProxyFor(rt *gov.Route, addr string, transport http.RoundTripper) *httputil.ReverseProxy {
	u, err := url.Parse("http://" + stripScheme(addr))
	if err != nil {
		u = &url.URL{Scheme: "http"}
	}
	return &httputil.ReverseProxy{
		Transport: transport,
		Director: func(req *http.Request) {
			req.URL.Scheme = u.Scheme
			req.URL.Host = u.Host
			if rt.Strip {
				p := strings.TrimPrefix(req.URL.Path, rt.Prefix)
				if p == "" {
					p = "/"
				}
				if !strings.HasPrefix(p, "/") {
					p = "/" + p
				}
				req.URL.Path = p
				req.URL.RawPath = ""
			}
			g.inject(req)
		},
	}
}

func (g *Gateway) inject(req *http.Request) {
	if _, ok := req.Header["User-Agent"]; !ok {
		req.Header.Set("User-Agent", "tenon-gateway")
	}
	if g.token != "" {
		req.Header.Set("X-Internal-Token", g.token)
	}
	if g.caller != "" {
		req.Header.Set("X-Caller-Service", g.caller)
	}
	if req.Header.Get("X-Forwarded-Proto") == "" {
		proto := "http"
		if req.TLS != nil {
			proto = "https"
		}
		req.Header.Set("X-Forwarded-Proto", proto)
	}
}

// match 按 Host 与最长前缀匹配静态转发规则。
func (g *Gateway) match(host, path string) *Route {
	st := g.state.Load()
	if st == nil {
		return nil
	}
	return matchRoute(st.routes, host, path)
}

func matchRoute(routes []*Route, host, path string) *Route {
	for _, r := range routes {
		if !gov.MatchHost(r.Host, host) {
			continue
		}
		if path == r.Prefix || strings.HasPrefix(path, r.Prefix+"/") || r.Prefix == "/" {
			return r
		}
	}
	return nil
}

// serve 带重试地转发请求；重试仅发生在响应未写出时。
func (g *Gateway) serve(c *gin.Context, st *staticState, rt *Route) {
	retries := retriesFor(c.Request, st.retries)
	var lastErr error
	for attempt := 0; attempt <= retries; attempt++ {
		instance, err := g.pick(c.Request.Context(), st, rt)
		if err != nil {
			response.Fail(c, errs.Unavailable("服务不可用: "+err.Error()))
			return
		}
		failed := false
		proxy := g.newProxy(rt, instance.URL("http"), st.transport)
		proxy.ErrorHandler = func(_ http.ResponseWriter, _ *http.Request, e error) {
			failed = true
			lastErr = e
		}
		proxy.ServeHTTP(c.Writer, c.Request)
		if !failed {
			g.balancer.Success(instance.ID)
			return
		}
		g.balancer.Fail(instance.ID)
		if c.Writer.Written() {
			// 已经开始写响应，无法安全重试
			break
		}
		if attempt < retries {
			g.log.Warn("网关转发失败，准备重试",
				zap.String("prefix", rt.Prefix), zap.String("target", instance.Addr),
				zap.Int("attempt", attempt+1), zap.Error(lastErr))
		}
	}
	msg := "网关转发失败"
	if lastErr != nil {
		msg += ": " + lastErr.Error()
	}
	response.Fail(c, errs.Unavailable(msg))
}

// newProxy 构造单次请求使用的反向代理，复用底层连接池。
func (g *Gateway) newProxy(rt *Route, target string, transport http.RoundTripper) *httputil.ReverseProxy {
	u, err := url.Parse(target)
	if err != nil {
		u = &url.URL{Scheme: "http"}
	}
	return &httputil.ReverseProxy{
		Transport: transport,
		Director: func(req *http.Request) {
			req.URL.Scheme = u.Scheme
			req.URL.Host = u.Host
			if rt.Strip {
				p := strings.TrimPrefix(req.URL.Path, rt.Prefix)
				if p == "" {
					p = "/"
				}
				if !strings.HasPrefix(p, "/") {
					p = "/" + p
				}
				req.URL.Path = p
				req.URL.RawPath = ""
			}
			if _, ok := req.Header["User-Agent"]; !ok {
				req.Header.Set("User-Agent", "tenon-gateway")
			}
			if g.token != "" {
				req.Header.Set("X-Internal-Token", g.token)
			}
			if g.caller != "" {
				req.Header.Set("X-Caller-Service", g.caller)
			}
			if req.Header.Get("X-Forwarded-Proto") == "" {
				proto := "http"
				if req.TLS != nil {
					proto = "https"
				}
				req.Header.Set("X-Forwarded-Proto", proto)
			}
		},
	}
}

// pick 选择目标实例。
func (g *Gateway) pick(ctx context.Context, st *staticState, rt *Route) (discovery.Instance, error) {
	if len(rt.Targets) > 0 {
		list := make([]discovery.Instance, 0, len(rt.Targets))
		for _, t := range rt.Targets {
			t = strings.TrimSpace(t)
			if t == "" {
				continue
			}
			list = append(list, discovery.Instance{ID: rt.Prefix + "@" + t, Addr: stripScheme(t), Healthy: true})
		}
		if ins, ok := g.balancer.Pick(rt.Prefix, list); ok {
			return ins, nil
		}
		return discovery.Instance{}, fmt.Errorf("规则 %s 未配置可用目标", rt.Prefix)
	}
	if st.registry == nil {
		return discovery.Instance{}, errors.New("未配置服务发现")
	}
	list, err := st.registry.Resolve(ctx, rt.Service)
	if err != nil {
		return discovery.Instance{}, err
	}
	if ins, ok := g.balancer.Pick(rt.Service, list); ok {
		return ins, nil
	}
	return discovery.Instance{}, fmt.Errorf("服务 %s 无可用实例", rt.Service)
}

func stripScheme(addr string) string {
	if i := strings.Index(addr, "://"); i >= 0 {
		return addr[i+3:]
	}
	return addr
}
