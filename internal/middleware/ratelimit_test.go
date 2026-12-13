package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/pkg/telemetry"
	"github.com/MITEZ360/tenon/pkg/utils"
)

// fakeLimiter 记录每次扣额度用的 key，并按 allow 决定放行。
// 用它而不是真令牌桶：这里要验的是「哪条路径、用什么维度去扣」，不是桶的算法。
type fakeLimiter struct {
	mu    sync.Mutex
	allow bool
	keys  []string
}

func (f *fakeLimiter) Allow(_ context.Context, key string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keys = append(f.keys, key)
	return f.allow, nil
}

func (f *fakeLimiter) Kind() string         { return "fake" }
func (f *fakeLimiter) SetRate(float64, int) {}

func (f *fakeLimiter) taken() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.keys))
	copy(out, f.keys)
	return out
}

// loadDefaultConfig 载入内置默认配置（不读文件），让限流开关取到出厂值。
func loadDefaultConfig(t *testing.T) {
	t.Helper()
	if _, err := config.Load(""); err != nil {
		t.Fatalf("加载默认配置失败: %v", err)
	}
	t.Cleanup(func() { _, _ = config.Load("") })
}

func newLimitEngine(t *testing.T, lim *fakeLimiter) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	e := gin.New()
	// 公开写入口由路由声明驱动；这里用最小实现模拟 routekit.Registry
	e.Use(SensitiveRateLimit(lim, false, fakePublicWrite{"/api/v1/frontend/events": true}))
	e.POST("/api/v1/auth/login", okHandler)
	e.GET("/api/v1/auth/profile", okHandler)
	e.GET("/api/v1/system/users", okHandler)
	e.POST("/api/v1/frontend/events", okHandler)
	return e
}

// fakePublicWrite 是 PublicWriteIndex 的测试替身。
type fakePublicWrite map[string]bool

func (f fakePublicWrite) IsPublicWrite(path string) bool { return f[path] }

// TestSensitiveRateLimitOnlyChargesAuthEntries 只有认证入口扣独立额度，
// 其余路径直接放行——否则 10rps 会把正常业务也压死。
func TestSensitiveRateLimitOnlyChargesAuthEntries(t *testing.T) {
	loadDefaultConfig(t)
	lim := &fakeLimiter{allow: true}
	e := newLimitEngine(t, lim)

	if w := serve(e, newRequest(http.MethodGet, "/api/v1/system/users")); w.Code != http.StatusOK {
		t.Fatalf("业务接口应放行，实际 %d", w.Code)
	}
	if got := lim.taken(); len(got) != 0 {
		t.Fatalf("业务接口不应消耗认证额度，实际扣了 %v", got)
	}

	if w := serve(e, newRequest(http.MethodPost, "/api/v1/auth/login")); w.Code != http.StatusOK {
		t.Fatalf("认证入口放行时不应拦截，实际 %d", w.Code)
	}
	got := lim.taken()
	if len(got) != 1 || got[0] != "auth:192.0.2.1" {
		t.Fatalf("认证入口应按 IP 扣一次额度，实际 %v", got)
	}
}

// TestSensitiveRateLimitRejects 超出独立额度时返回 429 + Retry-After。
func TestSensitiveRateLimitRejects(t *testing.T) {
	loadDefaultConfig(t)
	lim := &fakeLimiter{allow: false}
	e := newLimitEngine(t, lim)

	w := serve(e, newRequest(http.MethodPost, "/api/v1/auth/login"))
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("额度用尽应 429，实际 %d", w.Code)
	}
	if w.Header().Get("Retry-After") == "" {
		t.Fatal("429 应带 Retry-After")
	}
}

// TestSensitiveRateLimitHonorsSwitch 总开关关闭时认证入口也不限流：
// 管理端把 rate_limit.enabled 关掉，应当是全局效果，不能有漏网的分组。
func TestSensitiveRateLimitHonorsSwitch(t *testing.T) {
	loadDefaultConfig(t)
	if _, err := config.Apply(map[string]any{"rate_limit.enabled": false}); err != nil {
		t.Fatalf("关闭限流失败: %v", err)
	}
	lim := &fakeLimiter{allow: false}
	e := newLimitEngine(t, lim)

	if w := serve(e, newRequest(http.MethodPost, "/api/v1/auth/login")); w.Code != http.StatusOK {
		t.Fatalf("限流关闭时应放行，实际 %d", w.Code)
	}
	if got := lim.taken(); len(got) != 0 {
		t.Fatalf("限流关闭时不应扣额度，实际 %v", got)
	}
}

// TestRateLimitKeyByUser 登录后只按用户维度计，匿名走 IP 双桶：
// 同一出口 IP 后的多个用户不应互相挤占额度。
func TestRateLimitKeyByUser(t *testing.T) {
	loadDefaultConfig(t)
	user, ip, dev := &fakeLimiter{allow: true}, &fakeLimiter{allow: true}, &fakeLimiter{allow: true}

	gin.SetMode(gin.TestMode)
	e := gin.New()
	e.Use(func(c *gin.Context) {
		if uid := c.GetHeader("X-Test-User"); uid != "" {
			c.Set("user_id", uid)
		}
		c.Next()
	}, RateLimitDynamic(RateLimitDeps{Limiter: user, IP: ip, Device: dev, ByUser: true}))
	e.GET("/api/v1/system/users", okHandler)

	// 匿名：IP 硬上限 + 设备指纹各扣一次
	serve(e, newRequest(http.MethodGet, "/api/v1/system/users"))
	if got := ip.taken(); len(got) != 1 || got[0] != "ip:192.0.2.1" {
		t.Fatalf("匿名请求应扣 IP 额度，实际 %v", got)
	}
	if got := dev.taken(); len(got) != 1 || !strings.HasPrefix(got[0], "d:192.0.2.1:") {
		t.Fatalf("匿名请求应扣设备额度，实际 %v", got)
	}

	req := newRequest(http.MethodGet, "/api/v1/system/users")
	req.Header.Set("X-Test-User", "u-42")
	serve(e, req)
	if got := user.taken(); len(got) != 1 || got[0] != "u:u-42" {
		t.Fatalf("登录后应按用户计，实际 %v", got)
	}
	// 登录后不再消耗匿名额度：否则 NAT 下几百人会互相挤占
	if len(ip.taken()) != 1 || len(dev.taken()) != 1 {
		t.Fatalf("登录请求不应再扣匿名额度，实际 ip=%v dev=%v", ip.taken(), dev.taken())
	}
}

// TestAnonymoボdualBucketRejectsOnIPLimit IP 桶是硬上限：指纹桶还有额度也必须拒。
// 指纹可以伪造，IP 不能（至少要先换出口）。
func TestAnonymousRejectsOnIPLimit(t *testing.T) {
	loadDefaultConfig(t)
	ip := &fakeLimiter{allow: false}
	dev := &fakeLimiter{allow: true}

	gin.SetMode(gin.TestMode)
	e := gin.New()
	e.Use(RateLimitDynamic(RateLimitDeps{IP: ip, Device: dev}))
	e.GET("/api/v1/news", okHandler)

	if w := serve(e, newRequest(http.MethodGet, "/api/v1/news")); w.Code != http.StatusTooManyRequests {
		t.Fatalf("IP 额度用尽应 429，实际 %d", w.Code)
	}
	if len(dev.taken()) != 0 {
		t.Fatal("IP 桶先拒时不应再动设备桶")
	}
}

// TestIPv6AggregatesTo64 同一 /64 前缀下的不同地址必须共享额度：
// 一个用户通常控制整个 /64，按单地址限流换一个地址就绕过了。
func TestIPv6AggregatesTo64(t *testing.T) {
	if utils.ClientKey(newCtxWithIP(t, "2408:8207:1234:5678::1"), false) !=
		utils.ClientKey(newCtxWithIP(t, "2408:8207:1234:5678::ffff"), false) {
		t.Fatal("同一 /64 内的地址应聚合为同一个 key")
	}
	if utils.ClientKey(newCtxWithIP(t, "2408:8207:1234:5678::1"), false) ==
		utils.ClientKey(newCtxWithIP(t, "2408:8207:1234:5679::1"), false) {
		t.Fatal("不同 /64 不应合并")
	}
}

// TestDeviceFingerprintSplitsSameIP 同一 IP 下不同设备的指纹必须不同，
// 否则双桶退化成单桶，NAT 里的人继续互相挤占。
func TestDeviceFingerprintSplitsSameIP(t *testing.T) {
	a := newCtxWithUA(t, "Mozilla/5.0 Chrome/120.0.1 Safari/537.36")
	b := newCtxWithUA(t, "Mozilla/5.0 Firefox/121.0")
	if deviceFingerprint(a) == deviceFingerprint(b) {
		t.Fatal("不同浏览器应得到不同指纹")
	}
	// 版本号纳入指纹：区分度更高，代价是升级后该设备重新获得一份额度。
	// 这是有意取舍，不是遗漏。
	c := newCtxWithUA(t, "Mozilla/5.0 Chrome/121.0.1 Safari/537.36")
	if deviceFingerprint(a) == deviceFingerprint(c) {
		t.Fatal("版本变化应改变指纹")
	}
}

func newCtxWithIP(t *testing.T, ip string) *gin.Context {
	t.Helper()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	c.Request.RemoteAddr = "[" + ip + "]:1234"
	if !strings.Contains(ip, ":") {
		c.Request.RemoteAddr = ip + ":1234"
	}
	return c
}

func newCtxWithUA(t *testing.T, ua string) *gin.Context {
	t.Helper()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	c.Request.Header.Set("User-Agent", ua)
	c.Request.Header.Set("Accept-Language", "zh-CN")
	return c
}

// TestRateLimitDeniedIsRecorded 被拒时必须留下可告警的痕迹：
// 指标按 scope 计数（ip / device / user / auth），scope 同时写进
// gin.Context 供访问日志回溯。只返回 429 而不记来源，排查时不知道是哪个桶在拒。
func TestRateLimitDeniedIsRecorded(t *testing.T) {
	loadDefaultConfig(t)
	lim := &fakeLimiter{allow: false}

	gin.SetMode(gin.TestMode)
	e := gin.New()
	// 注入必须在限流之前：与真实路由一致（AuthGate 先于 RateLimitDynamic）
	e.Use(func(c *gin.Context) {
		if uid := c.GetHeader("X-Test-User"); uid != "" {
			c.Set("user_id", uid)
		}
		c.Next()
	}, RateLimitDynamic(RateLimitDeps{Limiter: lim, ByUser: true}))
	e.GET("/api/v1/system/users", okHandler)

	req := newRequest(http.MethodGet, "/api/v1/system/users")
	req.Header.Set("X-Test-User", "u-1")
	if w := serve(e, req); w.Code != http.StatusTooManyRequests {
		t.Fatalf("超限应 429，实际 %d", w.Code)
	}

	// 指标才是告警的来源，按 scope 断言而不是看返回值
	if got := deniedCount(t, "user"); got < 1 {
		t.Fatalf("user 桶被拒应计数，实际 %v", got)
	}
}

// deniedCount 读取指定 scope 的限流拒绝累计次数。
func deniedCount(t *testing.T, scope string) float64 {
	t.Helper()
	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatalf("采集指标失败: %v", err)
	}
	for _, mf := range families {
		if mf.GetName() != telemetry.RateLimitDenied {
			continue
		}
		for _, m := range mf.GetMetric() {
			for _, lp := range m.GetLabel() {
				if lp.GetName() == "scope" && lp.GetValue() == scope {
					return m.GetCounter().GetValue()
				}
			}
		}
	}
	return 0
}

// TestPublicWriteGetsOwnQuota 公开写入口必须走独立额度而不是全局限流：
// 它是外部可直接触达的攻击面，全站 200rps 对它没有意义。
func TestPublicWriteGetsOwnQuota(t *testing.T) {
	loadDefaultConfig(t)
	lim := &fakeLimiter{allow: true}
	e := newLimitEngine(t, lim)

	if w := serve(e, newRequest(http.MethodPost, "/api/v1/frontend/events")); w.Code != http.StatusOK {
		t.Fatalf("公开写入口应放行，实际 %d", w.Code)
	}
	got := lim.taken()
	if len(got) != 1 || !strings.HasPrefix(got[0], "pub:") {
		t.Fatalf("公开写入口应按 pub: 前缀计额度，实际 %v", got)
	}
}
