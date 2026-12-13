package e2e

import (
	"net/http"
	"testing"
)

// TestPasswordResetGate 「口令由别人设定 → 必须先改密」的整链闸门。
//
// 这条是安全边界而不是交互提示：重置后的口令只应能用来改密，不能直接
// 拿去调业务接口。覆盖五段——建号置位、登录带标记、业务接口 40310 拦截、
// 白名单放行、改密后清零且旧令牌作废。
func TestPasswordResetGate(t *testing.T) {
	e := newEnv(t)
	e.mustLogin("admin", "Admin@123456")

	// 管理员建号时设定的初始口令 → 必须置位。
	code, body := e.call(http.MethodPost, "/api/v1/users", map[string]any{
		"username": "resetuser", "password": "Init@123456", "nickname": "重置测试",
		"status": 1, "roleIds": []string{"r_user"},
	}, e.token)
	if code != http.StatusOK && code != http.StatusCreated {
		t.Fatalf("创建用户失败: %d %v", code, body)
	}
	uid, _ := dataOf(body)["id"].(string)
	if uid == "" {
		t.Fatalf("创建用户未返回 ID: %v", body)
	}

	// 首次登录：响应必须带 passwordReset，前端据此进强制改密页。
	code, body = e.login("resetuser", "Init@123456")
	if code != http.StatusOK {
		t.Fatalf("首次登录失败: %d %v", code, body)
	}
	user, _ := dataOf(body)["user"].(map[string]any)
	if user["passwordReset"] != true {
		t.Fatalf("首次登录应带 passwordReset=true，实际 %v", user["passwordReset"])
	}
	token := tokenOf(t, body)

	// 业务接口被闸门拦下：403 + 专门的业务码，而不是笼统的 40300。
	// 选一个「只需登录、不需权限点」的接口，确保命中的是闸门而不是 RBAC。
	code, body = e.call(http.MethodGet, "/api/v1/auth/sessions", nil, token)
	if code != http.StatusForbidden {
		t.Fatalf("未改密调业务接口应 403，实际 %d %v", code, body)
	}
	if codeOf(body) != 40310 {
		t.Fatalf("应返回 40310（需改密），实际 %v %v", body["code"], body)
	}

	// 白名单：读自己的资料必须放行，前端靠它渲染改密页。
	if code, body = e.call(http.MethodGet, "/api/v1/auth/profile", nil, token); code != http.StatusOK {
		t.Fatalf("读个人资料应放行，实际 %d %v", code, body)
	}

	// 改密后标记清零、全部会话作废。
	code, body = e.call(http.MethodPut, "/api/v1/auth/password", map[string]string{
		"oldPassword": "Init@123456", "newPassword": "Mine@123456",
	}, token)
	if code != http.StatusOK {
		t.Fatalf("改密失败: %d %v", code, body)
	}
	if code, _ = e.call(http.MethodGet, "/api/v1/auth/profile", nil, token); code != http.StatusUnauthorized {
		t.Fatalf("改密后旧令牌应失效，实际 %d", code)
	}

	// 新口令登录：标记消失，业务接口恢复可用。
	code, body = e.login("resetuser", "Mine@123456")
	if code != http.StatusOK {
		t.Fatalf("新口令登录失败: %d %v", code, body)
	}
	user, _ = dataOf(body)["user"].(map[string]any)
	if user["passwordReset"] != false {
		t.Fatalf("改密后 passwordReset 应为 false，实际 %v", user["passwordReset"])
	}
	if code, body = e.call(http.MethodGet, "/api/v1/auth/profile", nil, tokenOf(t, body)); code != http.StatusOK {
		t.Fatalf("改密后业务接口应可用，实际 %d %v", code, body)
	}

	// 管理员重置口令同样置位：重置不是「帮用户改」，而是「发一个新初始口令」。
	code, body = e.call(http.MethodPut, "/api/v1/users/"+uid+"/password",
		map[string]string{"password": "Reset@123456"}, e.token)
	if code != http.StatusOK {
		t.Fatalf("管理员重置失败: %d %v", code, body)
	}
	code, body = e.login("resetuser", "Reset@123456")
	if code != http.StatusOK {
		t.Fatalf("重置后登录失败: %d %v", code, body)
	}
	user, _ = dataOf(body)["user"].(map[string]any)
	if user["passwordReset"] != true {
		t.Fatal("管理员重置后应重新置位 passwordReset")
	}
}

func tokenOf(t *testing.T, body map[string]any) string {
	t.Helper()
	token, _ := dataOf(body)["token"].(map[string]any)
	access, _ := token["accessToken"].(string)
	if access == "" {
		t.Fatalf("响应缺少 accessToken: %v", body)
	}
	return access
}

func codeOf(body map[string]any) int {
	if v, ok := body["code"].(float64); ok {
		return int(v)
	}
	return 0
}
