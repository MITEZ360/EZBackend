package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/MITEZ360/tenon/internal/platform/routekit"
)

func okHandler(c *gin.Context) { c.Status(http.StatusOK) }

// newGateEngine 造一个只挂 gate 的引擎，用来验证「策略决定放行还是拒绝」。
func newGateEngine(t *testing.T, res *routekit.Resolver) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	e := gin.New()
	v1 := e.Group("/api/v1", AuthGate(GateDeps{Resolver: res}))
	mark := func(c *gin.Context) { c.Status(http.StatusOK) }
	reg := res.Registry()
	routekit.NewRouter(v1, reg, routekit.GroupPublic, "demo").GET("/pub", routekit.Public("公开内容"), mark)
	routekit.NewRouter(v1, reg, routekit.GroupAuthed, "demo").GET("/perm", routekit.Perm("demo:read"), mark)
	routekit.NewRouter(v1, reg, routekit.GroupAuthed, "demo").GET("/self", routekit.Self(), mark)
	res.Rebuild()
	return e
}

func hit(e *gin.Engine, path string, headers map[string]string) int {
	return hitMethod(e, http.MethodGet, path, headers)
}

func hitMethod(e *gin.Engine, method, path string, headers map[string]string) int {
	req := httptest.NewRequest(method, path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	e.ServeHTTP(w, req)
	return w.Code
}

// 匿名接口放行，受控接口在没有身份时拒绝。
func TestGateAnonPassesPermRejects(t *testing.T) {
	res := routekit.NewResolver(routekit.NewRegistry())
	e := newGateEngine(t, res)

	if code := hit(e, "/api/v1/pub", nil); code != http.StatusOK {
		t.Fatalf("公开接口应放行，实际 %d", code)
	}
	if code := hit(e, "/api/v1/perm", nil); code != http.StatusUnauthorized {
		t.Fatalf("受控接口未登录应 401，实际 %d", code)
	}
	if code := hit(e, "/api/v1/self", nil); code != http.StatusUnauthorized {
		t.Fatalf("登录即可接口未登录应 401，实际 %d", code)
	}
}

// 后台把受控接口改成公开后，不带任何凭据即可访问——热改必须真的生效。
func TestGateHonorsOverride(t *testing.T) {
	res := routekit.NewResolver(routekit.NewRegistry())
	e := newGateEngine(t, res)

	if code := hit(e, "/api/v1/perm", nil); code != http.StatusUnauthorized {
		t.Fatalf("改之前应 401，实际 %d", code)
	}
	res.SetOverrides([]routekit.Override{
		{Method: http.MethodGet, Path: "/api/v1/perm", Kind: routekit.KindPublic, Reason: "运营要求公开"},
	})
	if code := hit(e, "/api/v1/perm", nil); code != http.StatusOK {
		t.Fatalf("覆盖为公开后应放行，实际 %d", code)
	}
	// 恢复默认后立刻回到拒绝：覆盖集合是整体替换，不是累加。
	res.SetOverrides(nil)
	if code := hit(e, "/api/v1/perm", nil); code != http.StatusUnauthorized {
		t.Fatalf("恢复后应重新 401，实际 %d", code)
	}
}

// 没有声明策略的接口必须拒绝：这是 fail-closed 的最后一环。
func TestGateRejectsUndeclaredRoute(t *testing.T) {
	res := routekit.NewResolver(routekit.NewRegistry())
	gin.SetMode(gin.TestMode)
	e := gin.New()
	v1 := e.Group("/api/v1", AuthGate(GateDeps{Resolver: res}))
	v1.GET("/sneaky", okHandler)
	res.Rebuild()

	if code := hit(e, "/api/v1/sneaky", nil); code != http.StatusForbidden {
		t.Fatalf("未声明策略的接口应 403，实际 %d", code)
	}
}

// 仅密钥档不认用户令牌：即使带了 Authorization 也要 401。
func TestGateAPIKeyOnlyRejectsUserToken(t *testing.T) {
	res := routekit.NewResolver(routekit.NewRegistry())
	gin.SetMode(gin.TestMode)
	e := gin.New()
	open := e.Group("/api/open/v1", AuthGate(GateDeps{Resolver: res}))
	routekit.NewRouter(open, res.Registry(), routekit.GroupOpen, "news").
		POST("/news/batch", routekit.APIKey("news:ingest"), okHandler)
	res.Rebuild()

	code := hitMethod(e, http.MethodPost, "/api/open/v1/news/batch", map[string]string{
		"Authorization": "Bearer not-a-real-token",
	})
	if code != http.StatusUnauthorized {
		t.Fatalf("仅密钥接口带用户令牌应 401，实际 %d", code)
	}
}

// 开放分组里的「登录即可」只能按密钥判：缺密钥要报 40107，而不是 40100。
// 这组接口面向程序调用方，没有用户会话；报「请先登录」会把调用方引到错误方向。
func TestGateOpenSelfRequiresAPIKey(t *testing.T) {
	res := routekit.NewResolver(routekit.NewRegistry())
	gin.SetMode(gin.TestMode)
	e := gin.New()
	open := e.Group("/api/open/v1", AuthGate(GateDeps{Resolver: res}))
	routekit.NewRouter(open, res.Registry(), routekit.GroupOpen, "apikey").
		GET("/whoami", routekit.SelfLocked(), okHandler)
	res.Rebuild()

	req := httptest.NewRequest(http.MethodGet, "/api/open/v1/whoami", nil)
	w := httptest.NewRecorder()
	e.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("缺密钥应 401，实际 %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "40107") {
		t.Fatalf("缺密钥应返回 40107，实际 %s", w.Body.String())
	}
}
