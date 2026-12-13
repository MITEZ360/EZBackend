package middleware

import (
	"context"
	"crypto/tls"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/MITEZ360/tenon/internal/platform/config"
)

// 这组测试覆盖"每个请求都会经过、但一直没有断言"的中间件。
//
// middleware 包的覆盖率长期在 36% 附近，是全仓最低的一处——而它恰恰是
// 全站唯一入口。CORS 配错、安全头漏项、panic 泄漏堆栈、超时没有兜底，
// 这些都属于"不测就不知道"的问题。

func engineWith(mw ...gin.HandlerFunc) (*gin.Engine, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	e := gin.New()
	for _, m := range mw {
		e.Use(m)
	}
	e.GET("/x", func(c *gin.Context) { c.String(http.StatusOK, "ok") })
	return e, httptest.NewRecorder()
}

func do(e *gin.Engine, req *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	e.ServeHTTP(w, req)
	return w
}

// TestSecurityHeaders 安全头必须齐全：缺 nosniff 会让浏览器嗅探 MIME，
// 缺 X-Frame-Options 让页面可被 iframe 套住做点击劫持。
func TestSecurityHeaders(t *testing.T) {
	e, _ := engineWith(SecurityHeaders())
	w := do(e, httptest.NewRequest(http.MethodGet, "/x", nil))

	want := map[string]string{
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "SAMEORIGIN",
		"Referrer-Policy":        "strict-origin-when-cross-origin",
	}
	for k, v := range want {
		if got := w.Header().Get(k); got != v {
			t.Fatalf("%s 应为 %q，实际 %q", k, v, got)
		}
	}
	// Client Hints 声明：没有它浏览器不会回传指纹字段
	if !strings.Contains(w.Header().Get("Accept-CH"), "Sec-CH-UA-Platform") {
		t.Fatalf("Accept-CH 应声明设备指纹所需字段，实际 %q", w.Header().Get("Accept-CH"))
	}
	// Vary 必须包含 Accept-CH 同源字段，否则中间缓存会把不同设备的结果混用
	if !strings.Contains(w.Header().Get("Vary"), "Sec-CH-UA") {
		t.Fatalf("Vary 应包含 Sec-CH-UA，实际 %q", w.Header().Get("Vary"))
	}
	// 非 HTTPS 不发 HSTS：内网纯 HTTP 上发 HSTS 会让浏览器之后强制跳 https
	if h := w.Header().Get("Strict-Transport-Security"); h != "" {
		t.Fatalf("非 TLS 请求不应发 HSTS，实际 %q", h)
	}
}

// TestSecurityHeadersHSTSOnTLS HSTS 只在 TLS 上发。
func TestSecurityHeadersHSTSOnTLS(t *testing.T) {
	e, _ := engineWith(SecurityHeaders())
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.TLS = &tls.ConnectionState{}
	w := do(e, req)
	if h := w.Header().Get("Strict-Transport-Security"); !strings.Contains(h, "max-age=") {
		t.Fatalf("TLS 请求应发 HSTS，实际 %q", h)
	}
}

// TestRecoveryHidesStack panic 不能把堆栈或内部错误写到响应里：
// 堆栈会泄漏文件路径与函数名，是信息泄露的常见来源。日志里必须有。
func TestRecoveryHidesStack(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	gin.SetMode(gin.TestMode)
	e := gin.New()
	e.Use(Recovery(zap.New(core)))
	e.GET("/boom", func(*gin.Context) { panic("secret internal detail") })

	w := do(e, httptest.NewRequest(http.MethodGet, "/boom", nil))

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("panic 应返回 500，实际 %d", w.Code)
	}
	if strings.Contains(w.Body.String(), "secret internal detail") {
		t.Fatalf("响应不应泄漏 panic 内容: %s", w.Body.String())
	}
	// 但日志里必须有堆栈，否则线上无法定位
	if logs.Len() != 1 {
		t.Fatalf("应记一条 panic 日志，实际 %d", logs.Len())
	}
	ctx := logs.All()[0].ContextMap()
	if _, ok := ctx["stack"]; !ok {
		t.Fatalf("panic 日志应带 stack 字段，实际 %v", ctx)
	}
}

// TestRecoveryKeepsWrittenResponse 已经写出响应后再 panic，不能再写一次：
// 会导致 "superfluous WriteHeader" 并污染已发出的 body。
func TestRecoveryKeepsWrittenResponse(t *testing.T) {
	gin.SetMode(gin.TestMode)
	e := gin.New()
	e.Use(Recovery(zap.NewNop()))
	e.GET("/half", func(c *gin.Context) {
		c.String(http.StatusOK, "partial")
		panic("after write")
	})

	w := do(e, httptest.NewRequest(http.MethodGet, "/half", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("已写出的响应不应被改写，实际 %d", w.Code)
	}
	if w.Body.String() != "partial" {
		t.Fatalf("响应体被污染: %q", w.Body.String())
	}
}

// TestCORSAllowList 只有白名单内的 Origin 才回 Access-Control-Allow-Origin：
// 回显任意 Origin 等于对所有站点开放，配合 credentials 就是 CSRF 的跳板。
func TestCORSAllowList(t *testing.T) {
	cfg := config.CORS{
		AllowOrigins:     []string{"https://ok.example"},
		AllowMethods:     []string{"GET", "POST"},
		AllowHeaders:     []string{"Authorization"},
		AllowCredentials: true,
	}
	e, _ := engineWith(CORS(cfg))

	allowed := httptest.NewRequest(http.MethodOptions, "/x", nil)
	allowed.Header.Set("Origin", "https://ok.example")
	allowed.Header.Set("Access-Control-Request-Method", "POST")
	if w := do(e, allowed); w.Header().Get("Access-Control-Allow-Origin") != "https://ok.example" {
		t.Fatalf("白名单内的 Origin 应被放行，实际 %q", w.Header().Get("Access-Control-Allow-Origin"))
	}

	denied := httptest.NewRequest(http.MethodOptions, "/x", nil)
	denied.Header.Set("Origin", "https://evil.example")
	denied.Header.Set("Access-Control-Request-Method", "POST")
	if got := do(e, denied).Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("白名单外的 Origin 不应回显，实际 %q", got)
	}
}

// TestTimeoutWrites503 超时且没写出响应时给 503：
// 只设 context deadline 而不兜底，客户端会一直等到网关超时，看不到明确原因。
func TestTimeoutWrites503(t *testing.T) {
	gin.SetMode(gin.TestMode)
	e := gin.New()
	e.Use(Timeout(30 * time.Millisecond))
	e.GET("/slow", func(c *gin.Context) {
		// 模拟下游调用：等到 context 到期
		<-c.Request.Context().Done()
	})

	w := do(e, httptest.NewRequest(http.MethodGet, "/slow", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("超时应返回 503，实际 %d", w.Code)
	}
}

// TestTimeoutDisabled 配置为 0 时不介入。
func TestTimeoutDisabled(t *testing.T) {
	e, _ := engineWith(Timeout(0))
	if w := do(e, httptest.NewRequest(http.MethodGet, "/x", nil)); w.Code != http.StatusOK {
		t.Fatalf("未启用超时应正常放行，实际 %d", w.Code)
	}
}

// TestInternalOnly internal 令牌缺失或不符一律 403；
// 令牌为空配置时也必须拒绝（不能因为没配置就变成"谁都能进"）。
func TestInternalOnly(t *testing.T) {
	e, _ := engineWith(InternalOnly("s3cret"))

	ok := httptest.NewRequest(http.MethodGet, "/x", nil)
	ok.Header.Set("X-Internal-Token", "s3cret")
	if w := do(e, ok); w.Code != http.StatusOK {
		t.Fatalf("正确令牌应放行，实际 %d", w.Code)
	}

	bad := httptest.NewRequest(http.MethodGet, "/x", nil)
	bad.Header.Set("X-Internal-Token", "wrong")
	if w := do(e, bad); w.Code != http.StatusForbidden {
		t.Fatalf("错误令牌应 403，实际 %d", w.Code)
	}

	none := httptest.NewRequest(http.MethodGet, "/x", nil)
	if w := do(e, none); w.Code != http.StatusForbidden {
		t.Fatalf("缺失令牌应 403，实际 %d", w.Code)
	}

	// 未配置令牌时一律拒绝：留空不该等于开放
	open, _ := engineWith(InternalOnly(""))
	if w := do(open, httptest.NewRequest(http.MethodGet, "/x", nil)); w.Code != http.StatusForbidden {
		t.Fatalf("未配置令牌时应拒绝所有请求，实际 %d", w.Code)
	}
}

// TestNoCache 禁用缓存头。
func TestNoCache(t *testing.T) {
	e, _ := engineWith(NoCache())
	w := do(e, httptest.NewRequest(http.MethodGet, "/x", nil))
	if !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("Cache-Control 应含 no-store，实际 %q", w.Header().Get("Cache-Control"))
	}
	if w.Header().Get("Pragma") != "no-cache" {
		t.Fatalf("Pragma 应为 no-cache，实际 %q", w.Header().Get("Pragma"))
	}
}

// TestMetricsHandlerRequiresToken /metrics 暴露进程与业务指标，
// 不能匿名可读：goroutine 数、连接池、调用量对攻击者是免费的侦察信息。
func TestMetricsHandlerRequiresToken(t *testing.T) {
	e, _ := engineWith()
	e.GET("/metrics", MetricsHandler("tok"))

	w := do(e, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("无令牌应 401，实际 %d", w.Code)
	}

	bad := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	bad.Header.Set("Authorization", "Bearer wrong")
	if w := do(e, bad); w.Code != http.StatusUnauthorized {
		t.Fatalf("错误令牌应 401，实际 %d", w.Code)
	}

	ok := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	ok.Header.Set("Authorization", "Bearer tok")
	w2 := do(e, ok)
	if w2.Code != http.StatusOK {
		t.Fatalf("正确令牌应 200，实际 %d", w2.Code)
	}
	// 至少要能看到 Go 运行时指标，否则资源类问题无法采集
	if !strings.Contains(w2.Body.String(), "go_goroutines") {
		t.Fatalf("响应应包含 go_goroutines，实际前 200 字节: %.200s", w2.Body.String())
	}
}

// TestMetricsHandlerOpenWhenNoToken 未配置令牌时开放抓取：
// 该端点通常只在内网暴露，配了令牌才要求。这属于部署选择，不是安全默认。
func TestMetricsHandlerOpenWhenNoToken(t *testing.T) {
	e, _ := engineWith()
	e.GET("/metrics", MetricsHandler(""))
	if w := do(e, httptest.NewRequest(http.MethodGet, "/metrics", nil)); w.Code != http.StatusOK {
		t.Fatalf("未配置令牌时应开放，实际 %d", w.Code)
	}
}

// TestRateLimitGlobal 全局限流：超限 429 且带 Retry-After，
// 缓存故障时放行（不能把缓存不可用放大成全站拒服务）。
func TestRateLimitGlobal(t *testing.T) {
	loadDefaultConfig(t)
	cfg := config.RateLimit{Enabled: true, ByUser: true}

	denied := &fakeLimiter{allow: false}
	e, _ := engineWith(RateLimit(cfg, denied, false))
	w := do(e, httptest.NewRequest(http.MethodGet, "/x", nil))
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("超限应 429，实际 %d", w.Code)
	}
	if w.Header().Get("Retry-After") == "" {
		t.Fatal("429 应带 Retry-After")
	}

	broken := &errLimiter{}
	e2, _ := engineWith(RateLimit(cfg, broken, false))
	if w := do(e2, httptest.NewRequest(http.MethodGet, "/x", nil)); w.Code != http.StatusOK {
		t.Fatalf("限流存储故障应放行，实际 %d", w.Code)
	}

	off, _ := engineWith(RateLimit(config.RateLimit{Enabled: false}, denied, false))
	if w := do(off, httptest.NewRequest(http.MethodGet, "/x", nil)); w.Code != http.StatusOK {
		t.Fatalf("未启用应放行，实际 %d", w.Code)
	}
}

// errLimiter 模拟缓存不可用。
type errLimiter struct{}

func (errLimiter) Allow(context.Context, string) (bool, error) { return false, errLimiterErr }
func (errLimiter) Kind() string                                { return "broken" }
func (errLimiter) SetRate(float64, int)                        {}

var errLimiterErr = errors.New("cache down")
