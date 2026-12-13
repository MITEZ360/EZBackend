package e2e

import (
	"net/http"
	"testing"
	"time"
)

// TestOperationTraceByTraceID 链路视图的整链：请求 → 审计落库 → 按链路号取回。
//
// 审计是异步批量写入（1s tick），所以这里轮询等待——被测的是「通道是否贯通」，
// 不是落库延迟；用固定 sleep 会让用例在慢机器上偶发失败。
func TestOperationTraceByTraceID(t *testing.T) {
	e := newEnv(t)
	e.mustLogin("admin", "Admin@123456")

	code, body := e.call(http.MethodPut, "/api/v1/auth/profile", map[string]any{
		"nickname": "审计链路",
	}, e.token)
	if code != http.StatusOK {
		t.Fatalf("更新资料失败: %d %v", code, body)
	}
	traceID, _ := body["traceId"].(string)
	if traceID == "" {
		t.Fatalf("成功响应应带 traceId，实际 %v", body)
	}

	var rows []any
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		code, got := e.call(http.MethodGet, "/api/v1/logs/trace/"+traceID, nil, e.token)
		if code != http.StatusOK {
			t.Fatalf("按链路查询失败: %d %v", code, got)
		}
		if list, _ := dataOf(got)["list"].([]any); len(list) > 0 {
			rows = list
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if len(rows) == 0 {
		t.Fatal("该链路应至少落一条审计记录")
	}
	row, _ := rows[0].(map[string]any)
	if row["traceId"] != traceID {
		t.Fatalf("返回记录的链路号应为 %s，实际 %v", traceID, row["traceId"])
	}
	if row["path"] != "/api/v1/auth/profile" {
		t.Fatalf("链路记录应指向本次请求，实际 %v", row["path"])
	}

	// 不存在的链路返回空列表而不是 404：链路号是弱标识，查不到是正常结果，
	// 用 404 会让前端把「没有关联记录」当成错误弹窗。
	code, got := e.call(http.MethodGet, "/api/v1/logs/trace/not-a-real-trace", nil, e.token)
	if code != http.StatusOK {
		t.Fatalf("不存在的链路应返回空列表，实际 %d %v", code, got)
	}
	if list, _ := dataOf(got)["list"].([]any); len(list) != 0 {
		t.Fatalf("不存在的链路不应有记录，实际 %v", list)
	}

	// 匿名访问必须被拦：日志内容含请求体，不能靠「知道 traceId」当凭据。
	if code, _ := e.call(http.MethodGet, "/api/v1/logs/trace/"+traceID, nil, ""); code != http.StatusUnauthorized {
		t.Fatalf("匿名访问链路应 401，实际 %d", code)
	}
}
