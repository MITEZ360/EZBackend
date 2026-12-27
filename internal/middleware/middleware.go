// Package middleware 提供 Gin 中间件：链路追踪、访问日志、异常恢复、跨域、安全头、限流、
// 认证鉴权与操作审计。
package middleware

import (
	"context"
	"fmt"
	"hash/fnv"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/MITEZ360/tenon/internal/platform/cache"
	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/internal/platform/lifecycle"
	"github.com/MITEZ360/tenon/pkg/errs"
	"github.com/MITEZ360/tenon/pkg/response"
	"github.com/MITEZ360/tenon/pkg/telemetry"
	"github.com/MITEZ360/tenon/pkg/utils"
)

// Trace 建立一次请求的链路上下文：trace-id、本进程的 span-id、trace-flags。
//
// 三者按 OTel Logs Data Model 的 TraceId / SpanId / TraceFlags 命名，取值遵循
// W3C Trace Context：trace-id 32 位、span-id 16 位、flags 2 位，都是小写十六进制。
// 缺了 span-id，日志只能说明「属于哪次请求」，说明不了「属于哪一步」。
func Trace() gin.HandlerFunc {
	return func(c *gin.Context) {
		// 自家网关的 X-Trace-Id 优先：内部约定，不要求 32 位十六进制。
		traceID := strings.TrimSpace(c.GetHeader("X-Trace-Id"))
		var flags string
		if id, parent, f, ok := ParseTraceparent(c.GetHeader("traceparent")); ok {
			if traceID == "" {
				traceID = id
			}
			flags = f
			c.Set("parent_span_id", parent)
		}
		// 自己生成的必须是合法 trace-id：否则下游 axios/Collector 会判定无效，
		// 我们也就永远发不出 traceparent（客户端会拒绝非 32 位十六进制的值）。
		if traceID == "" {
			traceID = telemetry.NewTraceID()
		}
		if flags == "" {
			flags = "01"
		}
		spanID := telemetry.NewSpanID()

		c.Set("trace_id", traceID)
		c.Set("span_id", spanID)
		c.Set("trace_flags", flags)
		c.Header("X-Trace-Id", traceID)
		c.Header("X-Span-Id", spanID)
		// 只写 gin.Context 会让数据库日志与下游调用拿不到 trace_id；
		// 同时放进 request context，日志器与出站客户端读的是同一份。
		c.Request = c.Request.WithContext(
			telemetry.WithSpan(c.Request.Context(), traceID, spanID, flags))
		c.Next()
	}
}

// ParseTraceparent 解析 W3C Trace Context 的 traceparent 头。
//
// 格式：version "-" trace-id "-" parent-id "-" flags，四段定长十六进制。
// **trace-id 是第 2 段（32 位），parent-id 是第 3 段（16 位）**——这两段
// 长度不同，取错段不会报错，只会让本系统的 trace_id 变成上游的 span_id，
// 于是与上游链路永远对不上，现象是「APM 里两个系统各有一条孤立链路」。
//
// 规范要求：版本前缀必须是两个十六进制字符加连字符，trace-id 与 parent-id
// 都必须是全小写十六进制且不能全零，否则视为无效并重新开始追踪。
func ParseTraceparent(h string) (traceID, parentID, flags string, ok bool) {
	h = strings.TrimSpace(h)
	if len(h) < 55 {
		return "", "", "", false
	}
	parts := strings.SplitN(h, "-", 4)
	if len(parts) != 4 {
		return "", "", "", false
	}
	if len(parts[0]) != 2 || !isHex(parts[0]) || parts[0] == "ff" {
		return "", "", "", false
	}
	if len(parts[1]) != 32 || !isHex(parts[1]) || isAllZero(parts[1]) {
		return "", "", "", false
	}
	if len(parts[2]) != 16 || !isHex(parts[2]) || isAllZero(parts[2]) {
		return "", "", "", false
	}
	if len(parts[3]) != 2 || !isHex(parts[3]) {
		return "", "", "", false
	}
	return parts[1], parts[2], parts[3], true
}

func isHex(s string) bool {
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'f':
		default:
			return false
		}
	}
	return true
}

func isAllZero(s string) bool {
	for _, r := range s {
		if r != '0' {
			return false
		}
	}
	return true
}

// AccessLog 输出结构化访问日志，慢请求自动升级为 Warn。
func AccessLog(log *zap.Logger, slowThreshold time.Duration) gin.HandlerFunc {
	skip := []string{"/healthz", "/readyz", "/metrics", "/favicon.ico", "/uploads/"}
	return func(c *gin.Context) {
		for _, p := range skip {
			if strings.HasPrefix(c.Request.URL.Path, p) {
				c.Next()
				return
			}
		}
		start := time.Now()
		c.Next()
		cost := time.Since(start)
		route := c.FullPath()
		if route == "" {
			// 未匹配路由时与指标侧保持一致，避免同一请求在日志与指标里
			// 出现「空 route」和「unmatched」两种写法。
			route = "unmatched"
		}
		size := c.Writer.Size()
		if size < 0 {
			// 处理器没有写 body 时 gin 返回 -1；语义约定的 size 是字节数。
			size = 0
		}
		// 字段名一律用语义约定的属性名，采集端不需要再写映射表：
		// http.request.method / url.path / http.route / http.response.status_code /
		// http.server.request.duration（秒）/ http.response.body.size /
		// client.address / user_agent.original。
		fields := []zap.Field{
			zap.String("trace_id", c.GetString("trace_id")),
			zap.String("span_id", c.GetString("span_id")),
			zap.String("trace_flags", c.GetString("trace_flags")),
			zap.String("http.request.method", c.Request.Method),
			zap.String("url.path", c.Request.URL.Path),
			zap.String("http.route", route),
			zap.Int("http.response.status_code", c.Writer.Status()),
			zap.Float64("http.server.request.duration", cost.Seconds()),
			zap.Int("http.response.body.size", size),
			zap.String("client.address", utils.ClientIP(c, true)),
			zap.String("user_agent.original", c.Request.UserAgent()),
		}
		if uid := c.GetString("user_id"); uid != "" {
			fields = append(fields, zap.String("enduser.id", uid))
		}
		if scope := c.GetString("ratelimit_scope"); scope != "" {
			// 语义约定里没有限流桶的属性，保留自定义键，不硬套一个相近的标准名。
			fields = append(fields, zap.String("ratelimit_scope", scope))
		}
		switch {
		case c.Writer.Status() >= 500:
			log.Error("请求处理异常", fields...)
		case c.Writer.Status() >= 400:
			log.Warn("请求被拒绝", fields...)
		case slowThreshold > 0 && cost > slowThreshold:
			log.Warn("慢请求", fields...)
		default:
			log.Info("请求完成", fields...)
		}
	}
}

// Recovery 捕获 panic，记录堆栈并返回统一错误响应。
func Recovery(log *zap.Logger) gin.HandlerFunc {
	return gin.CustomRecoveryWithWriter(gin.DefaultErrorWriter, func(c *gin.Context, rec any) {
		log.Error("请求触发 panic",
			zap.Any("panic", rec),
			zap.String("trace_id", c.GetString("trace_id")),
			zap.String("path", c.Request.URL.Path),
			zap.String("method", c.Request.Method),
			zap.String("ip", utils.ClientIP(c, true)),
			zap.Stack("stack"),
		)
		if c.Writer.Written() {
			c.Abort()
			return
		}
		response.FailMsg(c, http.StatusInternalServerError, 50000, "服务内部错误，请联系管理员")
	})
}

// CORS 跨域配置。
func CORS(cfg config.CORS) gin.HandlerFunc {
	return cors.New(cors.Config{
		AllowOrigins:     cfg.AllowOrigins,
		AllowMethods:     cfg.AllowMethods,
		AllowHeaders:     cfg.AllowHeaders,
		ExposeHeaders:    cfg.ExposeHeaders,
		AllowCredentials: cfg.AllowCredentials,
		MaxAge:           time.Duration(cfg.MaxAge) * time.Second,
	})
}

type corsState struct {
	cfg *config.Config
	h   gin.HandlerFunc
}

// CORSFunc 按当前配置快照动态构建/复用 CORS 处理器：运行参数里改了
// cors.allow_origins 等配置后下一个请求即生效，不再停留在启动时的值。
func CORSFunc(src func() *config.Config) gin.HandlerFunc {
	var cur atomic.Pointer[corsState]
	return func(c *gin.Context) {
		cfg := src()
		if cfg == nil {
			c.Next()
			return
		}
		st := cur.Load()
		if st == nil || st.cfg != cfg {
			next := &corsState{cfg: cfg, h: CORS(cfg.CORS)}
			cur.Store(next)
			st = next
		}
		st.h(c)
	}
}

// SecurityHeaders 写入浏览器安全响应头。
func SecurityHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.Writer.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("X-XSS-Protection", "1; mode=block")
		// Client Hints 需要服务端显式声明，浏览器才会在后续请求里带上。
		// 这些值用于设备指纹（限流细分），不落库、不跨系统关联。
		// 注意：只在 HTTPS（secure context）下生效，内网纯 HTTP 时浏览器不给。
		h.Set("Accept-CH", "Sec-CH-UA, Sec-CH-UA-Mobile, Sec-CH-UA-Platform, Sec-CH-UA-Arch, Sec-CH-UA-Bitness")
		h.Set("Vary", "Sec-CH-UA, Sec-CH-UA-Mobile, Sec-CH-UA-Platform, Accept-Language")
		if c.Request.TLS != nil {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		c.Next()
	}
}

// RateLimit 全局限流，支持按用户或 IP 维度。
// lim 由缓存实现决定是进程内还是 Redis 分布式限流。
func RateLimit(cfg config.RateLimit, lim cache.Limiter, trustProxy bool) gin.HandlerFunc {
	if !cfg.Enabled || lim == nil {
		return func(c *gin.Context) { c.Next() }
	}
	return func(c *gin.Context) {
		key := utils.ClientIP(c, trustProxy)
		if cfg.ByUser {
			if uid := c.GetString("user_id"); uid != "" {
				key = "u:" + uid
			}
		}
		allowed, err := lim.Allow(c.Request.Context(), key)
		if err != nil {
			// 限流存储不可用时放行，避免把缓存故障放大成业务不可用
			c.Next()
			return
		}
		if !allowed {
			c.Header("Retry-After", "1")
			response.FailMsg(c, http.StatusTooManyRequests, 42900, "请求过于频繁，请稍后再试")
			return
		}
		c.Next()
	}
}

// RateLimitDeps 是动态限流的依赖。
type RateLimitDeps struct {
	// Limiter 是登录用户维度（ByUser 为 true 时生效）。
	Limiter cache.Limiter
	// IP 是匿名请求的硬上限：指纹可以伪造，出口 IP 不能（至少要先换出口）。
	IP cache.Limiter
	// Device 是匿名的 IP+设备指纹细分：把 NAT 后面的设备拆开，
	// 避免一个出口的人互相挤占额度。可伪造，所以只做分摊不做上限。
	Device     cache.Limiter
	TrustProxy bool
	ByUser     bool
}

// RateLimitDynamic 与 RateLimit 行为一致，但每次请求都读取当前配置，
// 用于管理端热更新限流阈值。
//
// 维度选择：
//   - 已登录且 ByUser：按 user_id，可追溯、可封号；
//   - 其余（匿名、公开接口）：双桶，IP 硬上限 + IP+指纹细分，任一超限即拒。
func RateLimitDynamic(d RateLimitDeps) gin.HandlerFunc {
	if d.Limiter == nil && d.IP == nil && d.Device == nil {
		return func(c *gin.Context) { c.Next() }
	}
	return func(c *gin.Context) {
		cfg := config.Get()
		if cfg == nil || !cfg.RateLimit.Enabled {
			c.Next()
			return
		}
		rl := cfg.RateLimit
		if d.ByUser && rl.ByUser {
			if uid := c.GetString("user_id"); uid != "" {
				if d.Limiter != nil && !allowOrReject(c, d.Limiter, "user", "u:"+uid) {
					return
				}
				c.Next()
				return
			}
		}
		// 匿名双桶：先过 IP 硬上限，再过分设备额度。
		ip := utils.ClientKey(c, d.TrustProxy)
		if d.IP != nil && !allowOrReject(c, d.IP, "ip", "ip:"+ip) {
			return
		}
		if d.Device != nil && !allowOrReject(c, d.Device, "device", "d:"+ip+":"+deviceFingerprint(c)) {
			return
		}
		c.Next()
	}
}

// deviceFingerprint 用请求头算设备标识，用于在同一出口 IP 下把设备拆开限流。
//
// 并入完整 UA（含版本）：区分度更高，代价是浏览器升级后指纹变化、该设备
// 重新获得一份额度。这是有意的取舍——懂技术的攻击者本来就能伪造整套请求头，
// 多给一份额度换来的区分度更值得；正常用户升级后也不会因此被拒（额度只会更宽松）。
//
// 不并入任何前端上报值：客户端上报同样可伪造，且埋点请求本身可能还没到
// 就先被限流。
func deviceFingerprint(c *gin.Context) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(c.GetHeader("User-Agent")))
	_, _ = h.Write([]byte(c.GetHeader("Accept-Language")))
	_, _ = h.Write([]byte(c.GetHeader("Sec-CH-UA-Platform")))
	_, _ = h.Write([]byte(c.GetHeader("Sec-CH-UA-Mobile")))
	return fmt.Sprintf("%08x", h.Sum32())
}

// authEntryPaths 是认证入口的固定集合，由 SensitiveRateLimit 单独限流。
//
// 写成精确路径而不是前缀：前缀会把 /api/v1/auth/profile 这类已登录接口
// 也算进 10rps，正常使用会莫名被限；而认证入口本身只有这七个。
var authEntryPaths = map[string]struct{}{
	"/api/v1/auth/login":          {},
	"/api/v1/auth/signup":         {},
	"/api/v1/auth/captcha":        {},
	"/api/v1/auth/refresh":        {},
	"/api/v1/auth/totp/verify":    {},
	"/api/v1/auth/oauth/callback": {},
	"/api/v1/auth/register":       {},
	"/api/v1/auth/sms/login":      {},
}

// SensitiveRateLimit 给认证入口叠加一组更小的独立额度。
//
// 独立额度而不是调低全站额度：全站 200rps 是按正常业务量定的，用它挡撞库
// 等于没挡；把全站压到 10rps 又会误伤正常请求。认证入口是攻击面最集中的
// 几跳，单独给 10rps/20burst（可按环境调），其余路径直接放行交给全局限流。
// PublicWriteIndex 是公开写入口的查询接口，由 routekit.Registry 实现。
//
// 用接口而不是具体类型：中间件不需要知道路由注册表的其余能力，也避免
// 两边互相 import。为 nil 时视为没有任何公开写入口（不额外限流）。
type PublicWriteIndex interface {
	IsPublicWrite(path string) bool
}

// SensitiveRateLimit 给认证入口与公开写入口加独立额度。
//
// 非认证/非公开写的请求直接放行——它由 RateLimitDynamic 按用户/IP 统一计。
func SensitiveRateLimit(lim cache.Limiter, trustProxy bool, pubWrite PublicWriteIndex) gin.HandlerFunc {
	if lim == nil {
		return func(c *gin.Context) { c.Next() }
	}
	return func(c *gin.Context) {
		path := c.Request.URL.Path
		prefix := ""
		if _, ok := authEntryPaths[path]; ok {
			prefix = "auth:"
		} else if pubWrite != nil && pubWrite.IsPublicWrite(path) {
			// 公开写入口由模块在路由声明时标记（routekit.PublicWrite），
			// 不再维护路径表：漏一行会静默降级成全局限流且无报错。
			prefix = "pub:"
		} else {
			c.Next()
			return
		}
		if !config.Get().RateLimit.Enabled {
			c.Next()
			return
		}
		scope := "auth"
		if prefix == "pub:" {
			scope = "pub"
		}
		// 认证入口按单 IP 计；公开写入口同样按 IPv6 /64 聚合，
		// 否则换一个地址就能持续刷埋点。
		key := prefix + utils.ClientKey(c, trustProxy)
		if !allowOrReject(c, lim, scope, key) {
			return
		}
		c.Next()
	}
}

// allowOrReject 扣一次额度；超限时直接写 429 并返回 false。
// 限流存储故障一律放行：把缓存故障放大成业务不可用是更坏的取舍。
// allowOrReject 扣一次额度，超限返回 429。
//
// scope 说明是哪个桶拒的（ip / device / user / auth）。它同时进指标与访问日志：
// 指标用来告警与调额度，日志用来在单次请求上回溯——只记其一都会在排查时缺一块。
func allowOrReject(c *gin.Context, lim cache.Limiter, scope, key string) bool {
	allowed, err := lim.Allow(c.Request.Context(), key)
	if err != nil {
		// 限流器故障时放行：宁可少挡一次，也不能因为缓存不可用把全站拒掉
		return true
	}
	if allowed {
		return true
	}
	telemetry.ObserveRateLimited(scope)
	c.Set("ratelimit_scope", scope)
	c.Header("Retry-After", "1")
	response.FailMsg(c, http.StatusTooManyRequests, 42900, "请求过于频繁，请稍后再试")
	return false
}

// NoCache 禁用接口缓存。
func NoCache() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
		c.Header("Pragma", "no-cache")
		c.Next()
	}
}

// InternalOnly 限制仅内网/服务间调用可访问（校验内部令牌）。
func InternalOnly(token string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if token == "" || c.GetHeader("X-Internal-Token") != token {
			response.FailMsg(c, http.StatusForbidden, 40300, "禁止访问")
			return
		}
		c.Next()
	}
}

// BodyLimit 限制请求体大小。
func BodyLimit(max int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		applyBodyLimit(c, max)
	}
}

// BodyLimitFunc 动态读取当前配置的 max_body_size；热修改后下一请求生效。
func BodyLimitFunc(src func() *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		var max int64
		if cfg := src(); cfg != nil {
			max = cfg.Server.MaxBodySize
		}
		applyBodyLimit(c, max)
	}
}

func applyBodyLimit(c *gin.Context, max int64) {
	if max > 0 {
		// 先看声明的长度：能直接判定超限就立刻 413，不必等 JSON 解码到
		// 一半才失败。解码中途超限时标准库只会给出 "unexpected EOF"，
		// 与"JSON 没写完整"无法区分，最终被报成 400。
		if c.Request.ContentLength > max {
			response.Fail(c, errs.PayloadTooLarge("请求体超过大小限制"))
			c.Abort()
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, max)
	}
	c.Next()
}

// Timeout 通过上下文超时约束下游调用（数据库、RPC 会感知该 deadline），
// 超时且尚未写出响应时返回 503。
func Timeout(d time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		if d <= 0 {
			c.Next()
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), d)
		defer cancel()
		c.Request = c.Request.WithContext(ctx)
		c.Next()
		if ctx.Err() == context.DeadlineExceeded && !c.Writer.Written() {
			response.FailMsg(c, http.StatusServiceUnavailable, 50300, "请求处理超时")
		}
	}
}

// Inflight 统计在途请求数，供优雅停机判断"活干完了没有"。
//
// 必须挂在整个中间件链的最外层：挂在里面会漏掉被限流、鉴权提前拦下的
// 请求，停机时就会多算；更糟的是漏掉 defer 的机会，计数只增不减。
func Inflight(state *lifecycle.State) gin.HandlerFunc {
	return func(c *gin.Context) {
		if state == nil {
			c.Next()
			return
		}
		done := state.Enter()
		defer done()
		c.Next()
	}
}
