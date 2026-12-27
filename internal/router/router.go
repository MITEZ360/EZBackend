// Package router 组装 Gin 引擎、全局中间件与业务路由。
//
// 三种形态共用同一套引擎：
//   - mono：全部业务路由挂载在一个进程内；
//   - gateway：只保留健康检查、指标、静态资源与反向代理；
//   - service：按 micro.modules 裁剪业务路由，一个进程只暴露部分模块。
//
// 本包不认识任何具体业务模块：路由由各模块在装配时通过 modulekit.Context
// 声明，这里只负责给出三组带中间件的挂载点（公开 / 登录后 / 开放接口）。
package router

import (
	"bytes"
	"context"
	"crypto/subtle"
	"html"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/MITEZ360/tenon/internal/apidocs"
	"github.com/MITEZ360/tenon/internal/govserver"
	"github.com/MITEZ360/tenon/internal/micro"
	"github.com/MITEZ360/tenon/internal/middleware"
	"github.com/MITEZ360/tenon/internal/platform/authn"
	"github.com/MITEZ360/tenon/internal/platform/authz"
	"github.com/MITEZ360/tenon/internal/platform/cache"
	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/internal/platform/database"
	"github.com/MITEZ360/tenon/internal/platform/lifecycle"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	"github.com/MITEZ360/tenon/internal/platform/routekit"
	"github.com/MITEZ360/tenon/internal/platform/storage"
	"github.com/MITEZ360/tenon/pkg/errs"
	"github.com/MITEZ360/tenon/pkg/i18n"
	"github.com/MITEZ360/tenon/pkg/response"
	"github.com/MITEZ360/tenon/web"
)

// Deps 路由依赖集合。业务侧的一切都在 Modules 里，本结构只含平台能力。
type Deps struct {
	Cfg     *config.Config
	Log     *zap.Logger
	DB      *gorm.DB
	Cache   cache.Cache
	Limiter cache.Limiter
	// AuthLimiter 是认证入口的独立额度（登录/验证码/刷新/第三方回调）。
	// 与 Limiter 分开是为了让「挡撞库」和「挡刷接口」用两套阈值，互不牵连。
	AuthLimiter cache.Limiter
	Storage     *storage.Manager
	JWT         *authn.Manager
	Authz       *authz.Loader
	// Gateway 非空时按网关模式装配：仅保留健康检查、指标、静态资源与转发规则。
	Gateway *micro.Gateway
	// Gov 是治理面控制服务；mono/service 形态由框架注入，gateway 形态为 nil。
	Gov *govserver.Server
	// GovReload 是数据面的手动刷新回调；gateway 形态由快照客户端提供。
	GovReload func() error
	// Modules 是模块装配上下文：路由闭包、会话校验器与审计器都由模块提供。
	Modules *modulekit.Context
	// Resolver 是路由鉴权策略解析器（代码默认 + 后台覆盖）；为 nil 时
	// 本包自建一个空解析器（仅测试场景）。
	Resolver *routekit.Resolver
	// Life 是进程生命周期状态：在途计数与排空标记。为 nil 时相关能力自动关闭。
	Life *lifecycle.State
}

// New 创建 HTTP 引擎。
func New(d Deps) *gin.Engine {
	if d.Cfg.Server.Mode == "release" {
		gin.SetMode(gin.ReleaseMode)
	}
	e := gin.New()
	e.RedirectTrailingSlash = true
	e.RemoveExtraSlash = true

	e.ContextWithFallback = true
	// 可信代理必须按网段配置，不能靠布尔开关：
	// 不信任任何代理时，网关后的请求 IP 全是网关地址（全站一个限流桶）；
	// 信任任意来源时，攻击者换一个 X-Forwarded-For 就换一份额度。
	switch {
	case len(d.Cfg.Server.TrustedProxies) > 0:
		if err := e.SetTrustedProxies(d.Cfg.Server.TrustedProxies); err != nil {
			d.Log.Warn("trusted_proxies 配置无效，已退回不信任任何代理", zap.Error(err))
			_ = e.SetTrustedProxies(nil)
		}
	case d.Cfg.Server.TrustProxy:
		// 兼容旧配置：显式开启时才信任所有来源，并在日志里提醒换成网段
		d.Log.Warn("server.trust_proxy=true 会信任任意来源的 X-Forwarded-For，" +
			"攻击者可以伪造来源 IP 绕过限流；请改用 server.trusted_proxies 指定网段")
		_ = e.SetTrustedProxies([]string{"0.0.0.0/0"})
	default:
		_ = e.SetTrustedProxies(nil)
	}

	// 动态读取当前配置快照：热更新 CORS / 请求体上限后无需重启即可生效。
	cfgSource := func() *config.Config {
		if cfg := config.Get(); cfg != nil {
			return cfg
		}
		return d.Cfg
	}
	e.Use(
		// 在途计数必须最外层：只有它能覆盖每一个进入引擎的请求，
		// 停机时"还剩几个没干完"才准。
		middleware.Inflight(d.Life),
		middleware.Recovery(d.Log),
		i18n.Middleware(d.Cfg.I18n.DefaultLocale),
		middleware.Trace(),
		middleware.AccessLog(d.Log, 500*time.Millisecond),
		middleware.CORSFunc(cfgSource),
		middleware.SecurityHeaders(),
		middleware.BodyLimitFunc(cfgSource),
		middleware.Metrics(),
	)

	// 本地上传目录公开只读：资讯图标、封面这类资源要能被客户端直接渲染，
	// 不能再经过登录态。必须在 e.Use 之后挂载，才能带上 nosniff 等安全响应头。
	// 对象存储模式下返回的是外链，无需挂载。
	if d.Gateway == nil && d.Storage != nil && d.Storage.Kind() == "local" {
		base := strings.TrimSuffix(d.Cfg.Storage.BaseURL, "/")
		if base == "" {
			base = "/uploads"
		}
		dir := d.Cfg.Storage.LocalDir
		if dir == "" {
			dir = "data/uploads"
		}
		e.Static(base, dir)
	}

	// ---- 健康检查与监控 ----
	d.healthRoutes(e)
	if d.Cfg.Metrics.Enabled {
		e.GET(d.Cfg.Metrics.Path, middleware.MetricsHandler(d.Cfg.Metrics.Token))
	}

	// ---- 治理面内部接口 ----
	// 控制面（mono/service）提供快照与订阅；数据面（gateway）提供手动刷新入口。
	// 这组接口不经过用户会话，用内置令牌鉴权，也不进 swagger。
	internalGov := e.Group("/internal/gov", d.internalOnly())
	if d.Gov != nil {
		d.Gov.Register(internalGov)
	}
	if d.Modules != nil {
		for _, mount := range d.Modules.InternalRoutes() {
			mount(internalGov)
		}
	}
	if d.GovReload != nil {
		internalGov.POST("/reload", func(c *gin.Context) {
			if err := d.GovReload(); err != nil {
				_ = c.Error(err)
				response.Fail(c, errs.Internal("刷新治理配置失败").WithCause(err))
				return
			}
			response.OK(c, gin.H{"reloaded": true})
		})
	}

	// 限流器在网关分支前构造：网关形态也需要边缘限流（见下）。
	limiter := d.Limiter
	if limiter == nil {
		limiter = cache.NewLimiter(d.Cache, d.Cfg.RateLimit.RPS, d.Cfg.RateLimit.Burst)
	}
	// 匿名请求的双桶：IP 硬上限 + IP+设备指纹细分。IP 额度必须更大，
	// 否则设备桶会先撞，硬上限就形同虚设。
	ipLimiter := cache.NewLimiter(d.Cache, d.Cfg.RateLimit.IPRPS, d.Cfg.RateLimit.IPBurst)
	deviceLimiter := cache.NewLimiter(d.Cache, d.Cfg.RateLimit.DeviceRPS, d.Cfg.RateLimit.DeviceBurst)

	// ---- 网关形态：数据面转发 ----
	//
	// /api/* 走快速路径（保持原有行为）；其余路径由 NoRoute 进入网关尝试按
	// Host/整站规则转发（多项目按域名分流时项目页面与静态资源都要透传），
	// 没有命中的才回落到网关自带控制台资源与单页应用。
	// 网关形态不挂载独立静态目录与文档：否则 /assets、/uploads、docs 路径
	// 会在进入转发前被本地路由截走，项目站点永远拿不到完整页面。
	if d.Gateway != nil {
		// 边缘限流：网关直面公网，不能把流量洪峰原样放进后端。按真实客户端
		// IP 聚合（依赖 server.trusted_proxies 解析代理链），Redis 模式跨副本共享。
		e.Use(middleware.RateLimitDynamic(middleware.RateLimitDeps{
			Limiter: limiter, IP: ipLimiter, Device: deviceLimiter,
			TrustProxy: d.Cfg.Server.TrustProxy,
		}))
		e.Any("/api/*path", d.Gateway.Handler())
		e.NoRoute(d.gatewayFallback)
		return e
	}

	// ---- 静态资源与单页应用 ----
	// server.web_dir 指向外部前端目录时：/ 托管外部用户端，内置控制台挂到 /admin/。
	if wd := strings.TrimSpace(d.Cfg.Server.WebDir); wd != "" && wd != "web" && externalWebDir(wd) == "" {
		d.Log.Warn("server.web_dir 未找到 index.html，仍按内置控制台根路径托管",
			zap.String("web_dir", wd))
	}
	mountSPA(e, d.Cfg.Server, d.documentTitle)

	// ---- 自动接口文档（开发环境默认开启，生产默认禁用）----
	if d.Cfg.Docs.UseDocs(d.Cfg.IsProd()) {
		mountDocs(e, d.Cfg.Docs)
	}

	authDeps := middleware.AuthDeps{
		JWT: d.JWT, Authz: d.Authz, Sessions: d.Modules.Sessions,
	}

	// 路由鉴权声明在这里汇总：模块只写 routekit.Perm/Self/Anon/APIKey，
	// 判定统一由 AuthGate 按「后台覆盖 ?? 代码默认」完成。
	resolver := d.Resolver
	if resolver == nil {
		resolver = routekit.NewResolver(routekit.NewRegistry())
	}
	// 注册表与解析器必须共用同一个实例：前者记账，后者查默认值。
	reg := resolver.Registry()

	// 密钥能力来自 apikey 模块；该模块被裁掉时开放接口整组不存在。
	keyAuth, _ := d.Modules.Lookup(modulekit.TokenAPIKey).(middleware.APIKeyAuthenticator)

	// gate 是所有业务接口的唯一鉴权入口。它按路由查策略，因此后台改了档位
	// 下一个请求就生效，不需要重建引擎。
	gate := middleware.AuthGate(middleware.GateDeps{
		Auth:       authDeps,
		APIKey:     keyAuth,
		Resolver:   resolver,
		TrustProxy: d.Cfg.Server.TrustProxy,
	})

	// ---- 公开接口：按 IP 限流，避免登录爆破把服务打满 ----
	// 使用动态版本：管理端调整限流阈值后无需重启即可生效。
	v1 := e.Group("/api/v1")
	public := v1.Group("", gate,
		middleware.SensitiveRateLimit(d.AuthLimiter, d.Cfg.Server.TrustProxy, reg),
		middleware.RateLimitDynamic(middleware.RateLimitDeps{
			Limiter: limiter, IP: ipLimiter, Device: deviceLimiter,
			TrustProxy: d.Cfg.Server.TrustProxy,
		}))
	for _, rg := range d.Modules.PublicRoutes() {
		rg.Fn(routekit.NewRouter(public, reg, routekit.GroupPublic, rg.Module))
	}

	// ---- 登录后接口：认证之后按用户维度限流 ----
	authed := v1.Group("", gate,
		middleware.RequirePasswordChanged(),
		middleware.RateLimitDynamic(middleware.RateLimitDeps{
			Limiter: limiter, IP: ipLimiter, Device: deviceLimiter,
			TrustProxy: d.Cfg.Server.TrustProxy, ByUser: true,
		}),
		middleware.Audit(d.Modules.Auditor, d.Modules.Events))
	for _, rg := range d.Modules.AuthedRoutes() {
		rg.Fn(routekit.NewRouter(authed, reg, routekit.GroupAuthed, rg.Module))
	}

	// ---- 开放接口：面向程序调用方，默认用 API 密钥；可后台改成公开 ----
	if keyAuth != nil {
		// 开放接口一并限流：内容接口默认公开，没有限流等于把整站内容
		// 敞开给爬虫。带密钥的请求按密钥维度计（user_id 为 ak:<id>），
		// 匿名请求回落到 IP 维度。
		open := e.Group("/api/open/v1", gate,
			middleware.RateLimitDynamic(middleware.RateLimitDeps{
				Limiter: limiter, IP: ipLimiter, Device: deviceLimiter,
				TrustProxy: d.Cfg.Server.TrustProxy, ByUser: true,
			}))
		for _, rg := range d.Modules.OpenRoutes() {
			rg.Fn(routekit.NewRouter(open, reg, routekit.GroupOpen, rg.Module))
		}
	}

	// 挂载结束才能确认全部声明，此时重建默认值索引，供 gate 逐请求解析。
	resolver.Rebuild()

	e.NoRoute(d.notFound)
	return e
}

// healthRoutes 注册存活与就绪探针。
func (d Deps) healthRoutes(e *gin.Engine) {
	e.GET("/healthz", func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		status := http.StatusOK
		checks := map[string]string{"self": "up"}
		if d.DB == nil {
			checks["database"] = "disabled"
		} else if err := database.Health(ctx, d.DB); err != nil {
			checks["database"] = "down: " + err.Error()
			status = http.StatusServiceUnavailable
		} else {
			checks["database"] = "up"
		}
		if d.Cache == nil {
			checks["cache"] = "disabled"
		} else if _, err := d.Cache.Exists(ctx, "__ping__"); err != nil {
			checks["cache"] = "down: " + err.Error()
			status = http.StatusServiceUnavailable
		} else {
			checks["cache"] = "up"
		}
		if d.Storage == nil {
			checks["storage"] = "disabled"
		} else if err := d.Storage.Health(ctx); err != nil {
			checks["storage"] = "down: " + err.Error()
			status = http.StatusServiceUnavailable
		} else {
			checks["storage"] = "up"
		}
		if d.Gateway != nil {
			checks["mode"] = "gateway"
		}
		c.JSON(status, gin.H{"status": map[bool]string{true: "up", false: "down"}[status == http.StatusOK],
			"version": d.Cfg.App.Version, "checks": checks, "time": time.Now().Format(time.RFC3339)})
	})
	e.GET("/readyz", func(c *gin.Context) {
		ctx := c.Request.Context()
		// 排空期间就绪探针必须失败：这是把本实例从负载均衡名单里摘掉的
		// 标准信号（Kubernetes readinessProbe、Nginx upstream 健康检查都认）。
		// 注意此时进程仍在正常服务，只是不再"准备好接新活"。
		if d.Life != nil && d.Life.Draining() {
			c.Header("Connection", "close")
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"ready":          false,
				"draining":       true,
				"activeRequests": d.Life.Inflight(),
				"drainSince":     d.Life.DrainSince().Format(time.RFC3339),
			})
			return
		}
		if d.DB != nil {
			if err := database.Health(ctx, d.DB); err != nil {
				c.JSON(http.StatusServiceUnavailable, gin.H{"ready": false, "error": "database: " + err.Error()})
				return
			}
		}
		if d.Cache != nil {
			if _, err := d.Cache.Exists(ctx, "__ping__"); err != nil {
				c.JSON(http.StatusServiceUnavailable, gin.H{"ready": false, "error": "cache: " + err.Error()})
				return
			}
		}
		if d.Storage != nil {
			if err := d.Storage.Health(ctx); err != nil {
				c.JSON(http.StatusServiceUnavailable, gin.H{"ready": false, "error": "storage: " + err.Error()})
				return
			}
		}
		c.JSON(http.StatusOK, gin.H{"ready": true})
	})
}

// gatewayFallback 是网关形态下未命中显式路由时的入口：先按 Host/路径规则
// 尝试转发（项目整站反代），没命中才回落到网关自带的控制台资源与页面。
// internalOnly 保护 /internal 路由：令牌未配置或请求头不匹配时一律 401。
func (d Deps) internalOnly() gin.HandlerFunc {
	token := ""
	if d.Cfg != nil {
		token = d.Cfg.Security.InternalToken
	}
	return func(c *gin.Context) {
		if token == "" {
			response.Fail(c, errs.Unauthorized("内部令牌未配置"))
			c.Abort()
			return
		}
		if subtle.ConstantTimeCompare([]byte(c.GetHeader("X-Internal-Token")), []byte(token)) != 1 {
			response.Fail(c, errs.Unauthorized("内部令牌无效"))
			c.Abort()
			return
		}
		c.Next()
	}
}

func (d Deps) gatewayFallback(c *gin.Context) {
	// /internal/ 只允许本进程显式注册的内部路由访问，任何未命中的路径都不能
	// 借网关转发到后端，也不能回落到 SPA。
	if strings.HasPrefix(c.Request.URL.Path, "/internal/") {
		response.Fail(c, errs.NotFound("内部接口不允许经网关访问"))
		return
	}
	if d.Gateway != nil && d.Gateway.TryServe(c) {
		return
	}
	if d.serveGatewayAsset(c) {
		return
	}
	d.notFound(c)
}

// serveGatewayAsset 托管网关二进制内嵌的控制台静态资源。
//
// 这些路径不能提前注册成显式路由：一旦注册，匹配到的项目 Host 请求 /assets
// 会被本地文件服务截走而不是转发给项目。只有网关未匹配到转发规则时才走这里。
func (d Deps) serveGatewayAsset(c *gin.Context) bool {
	if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
		return false
	}
	path := c.Request.URL.Path
	if path == "/favicon.ico" {
		c.Status(http.StatusNoContent)
		return true
	}
	if !strings.HasPrefix(path, "/assets/") && path != "/favicon.svg" {
		return false
	}
	sub, err := fs.Sub(web.FS, "dist")
	if err != nil {
		return false
	}
	if strings.HasPrefix(path, "/assets/") {
		c.Header("Cache-Control", "public, max-age=31536000, immutable")
	}
	http.FileServer(http.FS(sub)).ServeHTTP(c.Writer, c.Request)
	return true
}

// notFound 统一 404：接口返回 JSON，其余回退单页应用。
//
// 配置了外部用户端（server.web_dir）时：/admin 先跳转 /admin/，其余非接口
// 路径先尝试外部目录静态文件，未命中再回退外部 index.html（SPA 路由）。
func (d Deps) notFound(c *gin.Context) {
	p := c.Request.URL.Path
	if strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/uploads/") ||
		strings.HasPrefix(p, "/internal/") {
		response.Fail(c, errs.NotFound("接口不存在"))
		return
	}
	if dir := externalWebDir(d.Cfg.Server.WebDir); dir != "" {
		if p == "/admin" {
			c.Redirect(http.StatusMovedPermanently, "/admin/")
			return
		}
		d.serveExternalWeb(c, dir)
		return
	}
	serveIndex(c, d.documentTitle(c.Request.Context()))
}

// mountDocs 挂载 Swagger UI 与生成的 OpenAPI 描述。
// 描述来自 swag 生成的 apidocs 包，随二进制嵌入，不依赖外部文件。
func mountDocs(e *gin.Engine, cfg config.Docs) {
	base := cfg.EffectivePath()
	docJSON := base + "/doc.json"
	ui := ginSwagger.WrapHandler(swaggerFiles.Handler, ginSwagger.URL(docJSON))
	// 只注册一条通配路由：同一层既有静态段又有 *any 会触发 Gin 路由冲突，
	// 因此 doc.json 在 handler 内分流，而不是单独注册静态路径。
	e.GET(base+"/*any", func(c *gin.Context) {
		switch c.Param("any") {
		case "/doc.json":
			c.Header("Content-Type", "application/json; charset=utf-8")
			c.String(http.StatusOK, apidocs.SwaggerInfo.ReadDoc())
		case "", "/":
			c.Redirect(http.StatusFound, base+"/index.html")
		default:
			ui(c)
		}
	})
}

// mountSPA 托管前端两只来源之一：
//   - 默认：内置管理控制台挂在根路径，/assets 与 favicon 走内嵌资源；
//   - server.web_dir 指向外部目录：根路径留给外部用户端（由 notFound 兜底），
//     内置管理控制台挂到 /admin/，并支持子路径构建产物（VITE_BASE_PATH=/admin/）。
func mountSPA(e *gin.Engine, server config.Server, title func(context.Context) string) {
	if externalWebDir(server.WebDir) != "" {
		mountAdminSPA(e, "/admin", title)
		return
	}
	sub, err := fs.Sub(web.FS, "dist")
	if err != nil {
		return
	}
	fileServer := http.FileServer(http.FS(sub))

	e.GET("/assets/*filepath", func(c *gin.Context) {
		// 文件名含内容 hash，可安全长缓存
		c.Header("Cache-Control", "public, max-age=31536000, immutable")
		fileServer.ServeHTTP(c.Writer, c.Request)
	})
	e.GET("/favicon.svg", gin.WrapH(fileServer))
	e.GET("/favicon.ico", func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})
}

// externalWebDir 返回可用的外部前端目录；默认值 "web" 与目录不存在
// index.html 都视为未启用外部目录，避免半成品目录把控制台顶掉。
func externalWebDir(webDir string) string {
	dir := strings.TrimSpace(webDir)
	if dir == "" || dir == "web" {
		return ""
	}
	info, err := os.Stat(filepath.Join(dir, "index.html"))
	if err != nil || info.IsDir() {
		return ""
	}
	return dir
}

// mountAdminSPA 在外部用户端模式下把内嵌控制台挂到 base（/admin）。
// base 本身不单独注册路由，由 notFound 将 /admin 301 到 /admin/，避免
// Gin 静态段与通配段冲突；/admin/assets/* 走内容 hash 长缓存。
func mountAdminSPA(e *gin.Engine, base string, title func(context.Context) string) {
	sub, err := fs.Sub(web.FS, "dist")
	if err != nil {
		return
	}
	e.GET(base+"/*filepath", func(c *gin.Context) {
		rel := strings.TrimPrefix(c.Param("filepath"), "/")
		if rel == "" {
			serveIndex(c, title(c.Request.Context()))
			return
		}
		if rel == "favicon.ico" {
			c.Status(http.StatusNoContent)
			return
		}
		if strings.HasPrefix(rel, "assets/") {
			c.Header("Cache-Control", "public, max-age=31536000, immutable")
			if !serveEmbeddedFile(c, sub, rel) {
				c.Status(http.StatusNotFound)
			}
			return
		}
		if serveEmbeddedFile(c, sub, rel) {
			return
		}
		serveIndex(c, title(c.Request.Context()))
	})
}

// serveEmbeddedFile 读取内嵌产物中的单个文件并写入响应；目录/非法路径返回 false。
func serveEmbeddedFile(c *gin.Context, sub fs.FS, rel string) bool {
	name := strings.TrimPrefix(path.Clean("/"+rel), "/")
	if name == "" || name == "." || !fs.ValidPath(name) {
		return false
	}
	f, err := sub.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		return false
	}
	data, err := fs.ReadFile(sub, name)
	if err != nil {
		return false
	}
	ct := mime.TypeByExtension(path.Ext(name))
	if ct == "" {
		ct = http.DetectContentType(data)
	}
	c.Data(http.StatusOK, ct, data)
	return true
}

// serveExternalWeb 从外部用户端目录提供静态文件与 SPA 回退。
// 只有存在的普通文件才直接返回，其余路径回退 index.html；/assets 下缺失
// 资源返回 404 而不是 HTML，避免浏览器把 HTML 当 JS/CSS 解析。
func (d Deps) serveExternalWeb(c *gin.Context, dir string) {
	if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
		response.Fail(c, errs.NotFound("资源不存在"))
		return
	}
	clean := path.Clean("/" + strings.TrimPrefix(c.Request.URL.Path, "/"))
	rel := strings.TrimPrefix(clean, "/")
	if rel != "" {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if r, err := filepath.Rel(dir, full); err == nil &&
			r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)) {
			if info, err := os.Stat(full); err == nil && !info.IsDir() {
				if data, err := os.ReadFile(full); err == nil {
					if strings.HasPrefix(clean, "/assets/") {
						c.Header("Cache-Control", "public, max-age=31536000, immutable")
					}
					ct := mime.TypeByExtension(filepath.Ext(full))
					if ct == "" {
						ct = http.DetectContentType(data)
					}
					c.Data(http.StatusOK, ct, data)
					return
				}
			}
		}
	}
	if clean == "/favicon.ico" {
		c.Status(http.StatusNoContent)
		return
	}
	if strings.HasPrefix(clean, "/assets/") {
		c.Status(http.StatusNotFound)
		return
	}
	data, err := os.ReadFile(filepath.Join(dir, "index.html"))
	if err != nil {
		response.Fail(c, errs.NotFound("前端资源未打包"))
		return
	}
	c.Data(http.StatusOK, "text/html; charset=utf-8", data)
}

// defaultDocumentTitle 是 index.html 模板里的出厂占位标题，服务端渲染时会被
// 参数配置的 site.name 替换；仅当数据库与配置都取不到站点名时才会出现在页面上。
const defaultDocumentTitle = "Tenon 管理控制台"

var titleTagRe = regexp.MustCompile(`(?is)<title>.*?</title>`)

// documentTitle 解析首页应输出的标题：优先系统参数 site.name，其次 app.name。
func (d Deps) documentTitle(ctx context.Context) string {
	if d.DB != nil {
		var row struct{ Value string }
		if err := d.DB.WithContext(ctx).Raw(
			"SELECT value FROM sys_config WHERE config_key = ? AND deleted_at IS NULL LIMIT 1",
			"site.name").Scan(&row).Error; err == nil {
			if v := strings.TrimSpace(row.Value); v != "" {
				return v
			}
		}
	}
	cfg := config.Get()
	if cfg == nil {
		cfg = d.Cfg
	}
	if cfg != nil {
		if v := strings.TrimSpace(cfg.App.Name); v != "" {
			return v
		}
	}
	return defaultDocumentTitle
}

// injectTitle 把 index.html 里的静态 <title> 替换为当前站点名称，让浏览器在
// JS 与公开配置接口返回之前就显示正确标题，避免闪一下写死的默认标题。
func injectTitle(data []byte, title string) []byte {
	title = strings.TrimSpace(title)
	if title == "" {
		return data
	}
	replacement := []byte("<title>" + html.EscapeString(title) + "</title>")
	if titleTagRe.Match(data) {
		return titleTagRe.ReplaceAllFunc(data, func([]byte) []byte { return replacement })
	}
	if idx := bytes.Index(data, []byte("</head>")); idx >= 0 {
		out := make([]byte, 0, len(data)+len(replacement))
		out = append(out, data[:idx]...)
		out = append(out, replacement...)
		out = append(out, data[idx:]...)
		return out
	}
	return data
}

func serveIndex(c *gin.Context, title string) {
	data, err := fs.ReadFile(web.FS, "dist/index.html")
	if err != nil {
		c.String(http.StatusNotFound, i18n.T(c, "前端资源未打包"))
		return
	}
	c.Data(http.StatusOK, "text/html; charset=utf-8", injectTitle(data, title))
}
