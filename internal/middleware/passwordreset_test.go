package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/MITEZ360/tenon/internal/platform/authn"
)

// newResetEngine 挂上强制改密闸门，用固定的 identity 模拟不同登录态。
func newResetEngine(t *testing.T, id *authn.Identity) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	e := gin.New()
	e.Use(func(c *gin.Context) {
		if id != nil {
			c.Set("identity", id)
		}
		c.Next()
	}, RequirePasswordChanged())
	// 白名单四条
	e.PUT("/api/v1/auth/password", okHandler)
	e.POST("/api/v1/auth/logout", okHandler)
	e.GET("/api/v1/auth/profile", okHandler)
	e.POST("/api/v1/auth/refresh", okHandler)
	// 非白名单：都是「只需登录」的接口，确保命中的是闸门而不是别的中间件
	e.GET("/api/v1/auth/sessions", okHandler)
	e.GET("/api/v1/system/users", okHandler)
	return e
}

func resetIdentity(reset bool) *authn.Identity {
	return &authn.Identity{UserID: "u1", Username: "sam", Nickname: "Sam", PasswordReset: reset}
}

// TestPasswordResetGateMiddleware 覆盖四种登录态 × 两类路径。
func TestPasswordResetGateMiddleware(t *testing.T) {
	cases := []struct {
		name    string
		ident   *authn.Identity
		method  string
		path    string
		want    int
		wantHdr bool
	}{
		{"无标记时业务接口放行", resetIdentity(false), http.MethodGet, "/api/v1/system/users", http.StatusOK, false},
		{"有标记时业务接口被拦", resetIdentity(true), http.MethodGet, "/api/v1/system/users", http.StatusForbidden, true},
		{"有标记时列表类自服务也被拦", resetIdentity(true), http.MethodGet, "/api/v1/auth/sessions", http.StatusForbidden, true},
		{"有标记时改密放行", resetIdentity(true), http.MethodPut, "/api/v1/auth/password", http.StatusOK, false},
		{"有标记时登出放行", resetIdentity(true), http.MethodPost, "/api/v1/auth/logout", http.StatusOK, false},
		{"有标记时读自己资料放行", resetIdentity(true), http.MethodGet, "/api/v1/auth/profile", http.StatusOK, false},
		{"有标记时刷新令牌放行", resetIdentity(true), http.MethodPost, "/api/v1/auth/refresh", http.StatusOK, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newResetEngine(t, tc.ident)
			req := newRequest(tc.method, tc.path)
			w := serve(e, req)
			if w.Code != tc.want {
				t.Fatalf("%s %s 期望 %d，实际 %d（%s）", tc.method, tc.path, tc.want, w.Code, w.Body.String())
			}
			if tc.wantHdr && w.Header().Get("X-Password-Reset-Required") != "true" {
				t.Fatal("被拦下时应带 X-Password-Reset-Required: true，前端才能据此跳改密页")
			}
		})
	}
}

// TestPasswordResetGateBlocksWithBusinessCode 被拦时必须是 40310 而不是笼统的 40300：
// 前端据此区分「没权限」与「先改密码」，两者跳转目标不同。
func TestPasswordResetGateBlocksWithBusinessCode(t *testing.T) {
	e := newResetEngine(t, resetIdentity(true))
	w := serve(e, newRequest(http.MethodGet, "/api/v1/system/users"))

	var body struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是 JSON: %s", w.Body.String())
	}
	if body.Code != 40310 {
		t.Fatalf("业务码应为 40310，实际 %d", body.Code)
	}
}

// TestPasswordResetGateSkipsServiceIdentity 密钥身份不参与账号口令约束：
// 它是机器凭据，没有「首次登录」这回事。
func TestPasswordResetGateSkipsServiceIdentity(t *testing.T) {
	id := &authn.Identity{UserID: "ak:1", Kind: authn.KindService, PasswordReset: true}
	e := newResetEngine(t, id)
	if w := serve(e, newRequest(http.MethodGet, "/api/v1/system/users")); w.Code != http.StatusOK {
		t.Fatalf("服务身份应放行，实际 %d", w.Code)
	}
}

func newRequest(method, path string) *http.Request {
	return httptest.NewRequest(method, path, nil)
}

func serve(e *gin.Engine, req *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	e.ServeHTTP(w, req)
	return w
}
