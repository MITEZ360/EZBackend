package router

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/MITEZ360/tenon/internal/micro"
	"github.com/MITEZ360/tenon/internal/platform/cache"
	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/internal/platform/database"
	"github.com/MITEZ360/tenon/internal/platform/lifecycle"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
)

func testCfg() *config.Config {
	cfg := &config.Config{}
	cfg.App.Version = "9.9.9"
	cfg.App.Env = "dev"
	cfg.I18n.DefaultLocale = "zh"
	cfg.Server.MaxBodySize = 1 << 20
	cfg.Server.Mode = "release"
	docs := false
	cfg.Docs.Enabled = &docs
	cfg.Metrics.Path = "/metrics"
	cfg.CORS = config.CORS{
		AllowOrigins: []string{"*"},
		AllowMethods: []string{http.MethodGet, http.MethodPost},
		AllowHeaders: []string{"Content-Type", "Authorization"},
	}
	return cfg
}

func gatewayDeps(t *testing.T, cfg *config.Config) Deps {
	t.Helper()
	gw, err := micro.New(config.Micro{}, nil, "", "", zap.NewNop())
	if err != nil {
		t.Fatalf("构造网关失败: %v", err)
	}
	return Deps{Cfg: cfg, Log: zap.NewNop(), Gateway: gw}
}

func do(e *gin.Engine, method, target string, mutate func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	if mutate != nil {
		mutate(req)
	}
	w := httptest.NewRecorder()
	e.ServeHTTP(w, req)
	return w
}

func TestHealthAndReadyGateway(t *testing.T) {
	cfg := testCfg()
	d := gatewayDeps(t, cfg)
	e := New(d)

	// 未装配 DB/缓存/存储：对应分组标记为 disabled，整体仍算健康
	w := do(e, http.MethodGet, "/healthz", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("healthz 期望 200，实际 %d: %s", w.Code, w.Body.String())
	}
	var body struct {
		Status  string            `json:"status"`
		Version string            `json:"version"`
		Checks  map[string]string `json:"checks"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析 healthz 响应失败: %v", err)
	}
	if body.Status != "up" || body.Version != "9.9.9" || body.Checks["self"] != "up" ||
		body.Checks["database"] != "disabled" || body.Checks["cache"] != "disabled" ||
		body.Checks["storage"] != "disabled" || body.Checks["mode"] != "gateway" {
		t.Fatalf("healthz 内容错误: %+v", body)
	}
	if w = do(e, http.MethodGet, "/readyz", nil); w.Code != http.StatusOK ||
		!strings.Contains(w.Body.String(), `"ready":true`) {
		t.Fatalf("readyz 应就绪: code=%d body=%s", w.Code, w.Body.String())
	}

	// 接上真实 SQLite 与内存缓存：分组应为 up
	db, err := database.Open(config.DB{DSN: filepath.Join(t.TempDir(), "router.db")}, nil)
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	c, err := cache.New(config.Redis{}, nil)
	if err != nil {
		t.Fatalf("创建测试缓存失败: %v", err)
	}
	defer c.Close()
	d.DB, d.Cache = db, c
	e = New(d)
	w = do(e, http.MethodGet, "/healthz", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"database":"up"`) ||
		!strings.Contains(w.Body.String(), `"cache":"up"`) {
		t.Fatalf("依赖就绪时 healthz 应全 up: code=%d body=%s", w.Code, w.Body.String())
	}

	// 排空期间：就绪探针 503 并带 draining 标记，存活探针仍 200
	d.Life = lifecycle.New()
	d.Life.BeginDrain()
	e = New(d)
	w = do(e, http.MethodGet, "/readyz", nil)
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), `"draining":true`) {
		t.Fatalf("排空期间 readyz 应 503 且 draining=true: code=%d body=%s", w.Code, w.Body.String())
	}
	if w = do(e, http.MethodGet, "/healthz", nil); w.Code != http.StatusOK {
		t.Fatalf("排空期间存活探针仍应 200，实际 %d", w.Code)
	}
	d.Life = nil

	// 数据库断开：healthz 503 标 down；readyz 503 说明 database 出错
	sqlDB, _ := db.DB()
	_ = sqlDB.Close()
	e = New(d)
	w = do(e, http.MethodGet, "/healthz", nil)
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), `"database":"down:`) {
		t.Fatalf("DB 断开时 healthz 应 503: code=%d body=%s", w.Code, w.Body.String())
	}
	w = do(e, http.MethodGet, "/readyz", nil)
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), `"ready":false`) {
		t.Fatalf("DB 断开时 readyz 应 503: code=%d body=%s", w.Code, w.Body.String())
	}
}

func TestMetricsEndpoint(t *testing.T) {
	cfg := testCfg()
	cfg.Metrics.Enabled = true
	cfg.Metrics.Path = "/metrics"
	cfg.Metrics.Token = "scrape-token"
	e := New(gatewayDeps(t, cfg))

	w := do(e, http.MethodGet, "/metrics", nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("缺 token 应 401，实际 %d", w.Code)
	}
	w = do(e, http.MethodGet, "/metrics", func(r *http.Request) {
		r.Header.Set("Authorization", "Bearer wrong")
	})
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("错误 token 应 401，实际 %d", w.Code)
	}
	w = do(e, http.MethodGet, "/metrics", func(r *http.Request) {
		r.Header.Set("Authorization", "Bearer scrape-token")
	})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "go_goroutines") {
		t.Fatalf("正确 token 应返回指标: code=%d", w.Code)
	}
}

func TestInternalGovReload(t *testing.T) {
	cfg := testCfg()
	cfg.Security.InternalToken = "internal-secret"
	calls := 0
	var fail bool
	d := gatewayDeps(t, cfg)
	d.GovReload = func() error {
		calls++
		if fail {
			return errors.New("快照损坏")
		}
		return nil
	}
	e := New(d)

	// 未带令牌或令牌错误：401，不触发刷新
	for _, hdr := range []string{"", "wrong"} {
		w := do(e, http.MethodPost, "/internal/gov/reload", func(r *http.Request) {
			if hdr != "" {
				r.Header.Set("X-Internal-Token", hdr)
			}
		})
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("令牌 %q 应 401，实际 %d", hdr, w.Code)
		}
	}
	if calls != 0 {
		t.Fatalf("鉴权失败时不应触发刷新，实际调用 %d 次", calls)
	}

	w := do(e, http.MethodPost, "/internal/gov/reload", func(r *http.Request) {
		r.Header.Set("X-Internal-Token", "internal-secret")
	})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"reloaded":true`) || calls != 1 {
		t.Fatalf("刷新应成功并调用一次回调: code=%d body=%s calls=%d", w.Code, w.Body.String(), calls)
	}

	// 回调失败：兜底 500 并保留错误码
	fail = true
	w = do(e, http.MethodPost, "/internal/gov/reload", func(r *http.Request) {
		r.Header.Set("X-Internal-Token", "internal-secret")
	})
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), `"code":50000`) {
		t.Fatalf("刷新失败应 500/50000: code=%d body=%s", w.Code, w.Body.String())
	}
}

func TestNotFoundAndSPAFallback(t *testing.T) {
	d := gatewayDeps(t, testCfg())
	e := gin.New()
	e.NoRoute(d.notFound)

	// /api/ 前缀统一 JSON 404
	w := do(e, http.MethodGet, "/api/v1/not-exist", nil)
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), `"code":40400`) {
		t.Fatalf("接口 404 响应错误: code=%d body=%s", w.Code, w.Body.String())
	}
	// 其余路径回退单页应用入口（嵌入的 index.html）
	w = do(e, http.MethodGet, "/some/page", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("非接口路径应回退 SPA: code=%d ct=%s", w.Code, w.Header().Get("Content-Type"))
	}
}

func TestDocsMount(t *testing.T) {
	e := gin.New()
	mountDocs(e, config.Docs{Path: "docs/"})

	w := do(e, http.MethodGet, "/docs/doc.json", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "swagger") {
		t.Fatalf("doc.json 应返回 OpenAPI 文档: code=%d", w.Code)
	}
	w = do(e, http.MethodGet, "/docs/", nil)
	if w.Code != http.StatusFound {
		t.Fatalf("目录根应跳转到 index.html，实际 %d loc=%s", w.Code, w.Header().Get("Location"))
	}
	if loc := w.Header().Get("Location"); loc != "/docs/index.html" {
		t.Fatalf("跳转地址错误: %q", loc)
	}

	// 关闭文档时不应挂载（走 SPA 兜底，不返回 swagger 文档）
	cfg := testCfg()
	w2 := do(New(gatewayDeps(t, cfg)), http.MethodGet, "/docs/doc.json", nil)
	if w2.Code == http.StatusOK && strings.Contains(w2.Body.String(), "swagger") {
		t.Fatal("docs 关闭时不应暴露接口文档")
	}
}

func TestMonoEntryWithEmptyModules(t *testing.T) {
	cfg := testCfg()
	c, err := cache.New(config.Redis{}, nil)
	if err != nil {
		t.Fatalf("创建测试缓存失败: %v", err)
	}
	defer c.Close()
	d := Deps{
		Cfg: cfg, Log: zap.NewNop(),
		Cache:   c,
		Modules: modulekit.NewContext(modulekit.Context{Config: cfg, Cache: c, Log: zap.NewNop()}),
	}
	e := New(d)

	// 健康检查可用；未匹配的接口由统一 404 处理，不落入网关分支
	if w := do(e, http.MethodGet, "/healthz", nil); w.Code != http.StatusOK {
		t.Fatalf("mono 形态 healthz 应 200，实际 %d", w.Code)
	}
	w := do(e, http.MethodGet, "/api/v1/unknown", nil)
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), `"code":40400`) {
		t.Fatalf("mono 形态未知接口应 404/40400: code=%d body=%s", w.Code, w.Body.String())
	}
	if w := do(e, http.MethodGet, "/", nil); w.Code != http.StatusOK {
		t.Fatalf("mono 形态首页应可访问，实际 %d", w.Code)
	}
}

func TestInvalidTrustedProxiesFallsBack(t *testing.T) {
	cfg := testCfg()
	cfg.Server.TrustedProxies = []string{"not-a-cidr"}
	e := New(gatewayDeps(t, cfg))
	// 配置无效时退回“不信任任何代理”，请求仍可正常响应
	if w := do(e, http.MethodGet, "/healthz", nil); w.Code != http.StatusOK {
		t.Fatalf("代理配置无效不应影响服务启动: %d", w.Code)
	}
}
