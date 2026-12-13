package routekit

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func newGroup() (*gin.Engine, *gin.RouterGroup, *Registry) {
	gin.SetMode(gin.TestMode)
	e := gin.New()
	reg := NewRegistry()
	return e, e.Group("/api/v1"), reg
}

func ok(c *gin.Context) { c.Status(http.StatusOK) }

func expectPanic(t *testing.T, want string, fn func()) {
	t.Helper()
	defer func() {
		v := recover()
		if v == nil {
			t.Fatalf("期望 panic（%s），实际没有", want)
		}
		if s, _ := v.(string); s == "" || !strings.Contains(s, want) {
			t.Fatalf("panic 内容 %q 不含 %q", v, want)
		}
	}()
	fn()
}

// 分组与策略必须匹配：公开分组不能要求权限点，登录分组不能声明匿名。
func TestCheckRejectsMismatchedPolicy(t *testing.T) {
	_, g, reg := newGroup()

	expectPanic(t, "权限点", func() {
		NewRouter(g, reg, GroupPublic, "demo").GET("/x", Perm("a:b"), ok)
	})
	expectPanic(t, "公开分组", func() {
		NewRouter(g, reg, GroupAuthed, "demo").GET("/y", Anon("理由"), ok)
	})
	expectPanic(t, "没写理由", func() {
		NewRouter(g, reg, GroupPublic, "demo").GET("/z", Anon("  "), ok)
	})
	expectPanic(t, "未声明", func() {
		NewRouter(g, reg, GroupAuthed, "demo").GET("/w", Policy{}, ok)
	})
}

// 同一方法同一路径声明两次是复制粘贴事故，必须立刻暴露。
func TestDuplicateRoutePanics(t *testing.T) {
	_, g, reg := newGroup()
	r := NewRouter(g, reg, GroupAuthed, "demo")
	r.GET("/dup", Self(), ok)
	expectPanic(t, "重复声明", func() { r.GET("/dup", Self(), ok) })
}

// 声明必须能被解析器查到：鉴权判定靠它，查不到就等于没人管。
func TestResolverFindsDeclaredPolicy(t *testing.T) {
	_, g, reg := newGroup()
	NewRouter(g, reg, GroupAuthed, "demo").GET("/guarded", Perm("demo:read"), ok)
	res := NewResolver(reg)
	res.Rebuild()

	pol, source, found := res.Resolve(http.MethodGet, "/api/v1/guarded")
	if !found || pol.Kind != KindPerm || pol.Perm != "demo:read" || source != SourceDefault {
		t.Fatalf("解析结果不符: %+v source=%s found=%v", pol, source, found)
	}
	// 没有声明的路径必须查不到，调用方据此拒绝（fail-closed）。
	if _, _, found := res.Resolve(http.MethodGet, "/api/v1/ghost"); found {
		t.Fatal("未声明的路由不应解析出策略")
	}
}

// 后台覆盖优先于代码默认，且写死的路由不接受覆盖。
func TestResolverOverrideAndFixed(t *testing.T) {
	_, g, reg := newGroup()
	NewRouter(g, reg, GroupPublic, "news").GET("/pub", Public("公开内容"), ok)
	NewRouter(g, reg, GroupPublic, "auth").POST("/login", Anon("登录入口"), ok)
	res := NewResolver(reg)
	res.Rebuild()

	// 公开内容改成要权限点
	res.SetOverrides([]Override{
		{Method: http.MethodGet, Path: "/api/v1/pub", Kind: KindPerm, Perm: "news:read"},
		{Method: http.MethodPost, Path: "/api/v1/login", Kind: KindPerm, Perm: "auth:x"},
	})
	pol, source, _ := res.Resolve(http.MethodGet, "/api/v1/pub")
	if pol.Kind != KindPerm || pol.Perm != "news:read" || source != SourceOverride {
		t.Fatalf("覆盖未生效: %+v source=%s", pol, source)
	}
	// 登录入口是 Anon（Fixed），覆盖必须被丢弃，否则全站登不进来。
	pol, source, _ = res.Resolve(http.MethodPost, "/api/v1/login")
	if pol.Kind != KindAnon || source != SourceDefault {
		t.Fatalf("写死的路由被覆盖了: %+v source=%s", pol, source)
	}
	if n := res.Count(); n != 1 {
		t.Fatalf("生效覆盖数应为 1，实际 %d", n)
	}
}

// 匿名与登录即可路由不追加权限校验，注册后即可访问。
func TestOpenRoutesPassThrough(t *testing.T) {
	e, g, reg := newGroup()
	NewRouter(g, reg, GroupPublic, "demo").GET("/pub", Anon("登录前读取品牌配置"), ok)
	NewRouter(g, reg, GroupAuthed, "demo").GET("/self", Self(), ok)

	for _, p := range []string{"/api/v1/pub"} {
		w := httptest.NewRecorder()
		e.ServeHTTP(w, httptest.NewRequest(http.MethodGet, p, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("%s 应可直接访问，实际 %d", p, w.Code)
		}
	}
}

func TestRegistrySnapshotAndStats(t *testing.T) {
	_, g, reg := newGroup()
	NewRouter(g, reg, GroupPublic, "auth").POST("/login", Anon("登录入口"), ok)
	NewRouter(g, reg, GroupAuthed, "demo").GET("/a", Perm("demo:a"), ok)
	NewRouter(g, reg, GroupAuthed, "demo").GET("/b", Self(), ok)

	snap := reg.Snapshot()
	if len(snap) != 3 {
		t.Fatalf("期望 3 条声明，实际 %d", len(snap))
	}
	// 排序保证列表页稳定：/a < /b < /login
	if snap[0].Path != "/api/v1/a" || snap[2].Path != "/api/v1/login" {
		t.Fatalf("快照未按路径排序: %+v", snap)
	}
	if snap[0].Handler != "ok" {
		t.Fatalf("处理器名解析失败: %q", snap[0].Handler)
	}
	if snap[2].Reason != "登录入口" || snap[2].Module != "auth" {
		t.Fatalf("匿名理由或模块名丢失: %+v", snap[2])
	}
	st := reg.Stats()
	if st[KindAnon] != 1 || st[KindPerm] != 1 || st[KindSelf] != 1 {
		t.Fatalf("统计不符: %+v", st)
	}
}

// 绕过 routekit 直接挂在 /api/ 下的路由必须被审计出来。
func TestAuditFindsUndeclaredRoutes(t *testing.T) {
	e, g, reg := newGroup()
	NewRouter(g, reg, GroupAuthed, "demo").GET("/declared", Self(), ok)
	e.GET("/api/v1/sneaky", ok)
	e.GET("/healthz", ok)

	missing := reg.Audit(e.Routes())
	if len(missing) != 1 || missing[0] != "GET /api/v1/sneaky" {
		t.Fatalf("审计结果不符: %v", missing)
	}
}

func TestRouterGroup(t *testing.T) {
	_, g, reg := newGroup()
	if r := NewRouter(g, reg, GroupOpen, "news"); r.Group() != GroupOpen {
		t.Fatalf("分组标识丢失: %q", r.Group())
	}
}

// 公开写入口不能要求身份：声明成公开写却配权限点，独立额度的前提（无登录态、
// 按 IP 计）就不成立了。
func TestPublicWriteRequiresAnonymous(t *testing.T) {
	_, g, reg := newGroup()
	expectPanic(t, "公开写入口", func() {
		NewRouter(g, reg, GroupAuthed, "demo").
			POST("/write", Policy{Kind: KindPerm, Perm: "a:b", PublicWrite: true}, ok)
	})
}

// 声明为公开写入口的路径要能被限流中间件查到；未声明的不在集合里。
func TestPublicWriteIndexed(t *testing.T) {
	_, g, reg := newGroup()
	NewRouter(g, reg, GroupPublic, "demo").POST("/hooks/pay", PublicWrite("支付回调"), ok)
	NewRouter(g, reg, GroupPublic, "demo").GET("/news", Public("公开内容"), ok)

	if !reg.IsPublicWrite("/api/v1/hooks/pay") {
		t.Fatal("声明为公开写的路径应被索引")
	}
	if reg.IsPublicWrite("/api/v1/news") {
		t.Fatal("普通公开接口不应进公开写集合")
	}
}
