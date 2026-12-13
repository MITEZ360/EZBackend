package e2e

import (
	"net/http"
	"testing"
)

// TestFrontendEventsEndpointAcceptsAnonymous 前端埋点必须匿名可调：
// 登录页白屏时还没有令牌，要求登录等于把最需要的那类错误挡在门外。
func TestFrontendEventsEndpointAcceptsAnonymous(t *testing.T) {
	e := newEnv(t)

	body := map[string]any{"events": []map[string]any{
		{"type": "pageview", "page": "/login"},
		{"type": "error", "kind": "js", "page": "/login", "message": "boom"},
	}}
	code, _ := e.call(http.MethodPost, "/api/v1/frontend/events", body, "")
	if code != http.StatusNoContent {
		t.Fatalf("匿名上报应返回 204，实际 %d", code)
	}

	// 超过批量上限不报错，直接丢弃：埋点端点不该因为刷量返回 4xx 引发前端重试
	events := make([]map[string]any, 51)
	for i := range events {
		events[i] = map[string]any{"type": "pageview", "page": "/x"}
	}
	if code, _ := e.call(http.MethodPost, "/api/v1/frontend/events",
		map[string]any{"events": events}, ""); code != http.StatusNoContent {
		t.Fatalf("超量上报也应 204，实际 %d", code)
	}
}
