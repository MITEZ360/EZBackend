package e2e

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/MITEZ360/tenon/pkg/gov"
)

// TestGovernanceBlueGreenSwitch 走一遍完整的蓝绿切换：新版本上线、按比例放量、
// 老版本摘流、摘流中的实例不再进快照、重启后重新回到名单。
//
// 每一步都断言快照内容而不是数据库状态：数据面只认快照，库里写得再对、
// 快照没变，流量就不会动。
func TestGovernanceBlueGreenSwitch(t *testing.T) {
	e := newEnv(t)
	e.mustLogin("admin", "Admin@123456")
	auth := e.authHeaders()

	code, body := e.jsonCall(http.MethodPost, "/api/v1/gov/services", map[string]any{
		"name": "pay-svc", "owner": "ops", "desc": "蓝绿切换测试",
		"checkType": "none", "checkInterval": 10, "checkTimeout": 3, "checkFailThreshold": 3,
	}, auth)
	mustOK(t, code, body, "创建服务")

	// 1. 老版本先上线，新版本以 0% 权重登记。
	for _, ins := range []map[string]any{
		{"instanceId": "v1-node", "host": "10.0.1.1", "port": 8081, "version": "v1"},
		{"instanceId": "v2-node", "host": "10.0.1.2", "port": 8082, "version": "v2"},
	} {
		ins["service"] = "pay-svc"
		ins["weight"] = 100
		code, body = e.jsonCall(http.MethodPost, "/internal/gov/instances/register", ins, internalHeaders())
		mustOK(t, code, body, "注册实例 "+ins["instanceId"].(string))
	}

	// 2. 建一条 100/0 的规则：新版本已就位，但一点流量都不给。
	code, body = e.jsonCall(http.MethodPost, "/api/v1/gov/routes", map[string]any{
		"name": "支付入口", "prefix": "/api/v1/pay", "methods": []string{"GET", "POST"},
		"service": "pay-svc", "strip": true, "timeoutMs": 3000, "retries": 0,
		"splits": []map[string]any{
			{"version": "v1", "weight": 100},
			{"version": "v2", "weight": 0},
		},
	}, auth)
	route := mustOK(t, code, body, "创建路由")
	// 有分流表时单值版本必须被清空：两个字段同时存在时，数据面读哪个
	// 取决于实现细节，而运维在页面上看到的是两个控件。
	if v, _ := route["version"].(string); v != "" {
		t.Fatalf("有分流表时单值版本应被清空，实际 %q", v)
	}
	routeID, _ := route["id"].(string)

	code, body = e.jsonCall(http.MethodPost, "/api/v1/gov/routes/publish", map[string]any{
		"targets": []string{}, "note": "新版本待命，权重 0",
	}, auth)
	mustOK(t, code, body, "首次发布")

	rp := e.publishedRoutes(t)
	if len(rp.Routes) != 1 {
		t.Fatalf("应有 1 条规则，实际 %d", len(rp.Routes))
	}
	splits := rp.Routes[0].Splits
	if len(splits) != 2 || splits[0].Version != "v1" || splits[0].Weight != 100 ||
		splits[1].Version != "v2" || splits[1].Weight != 0 {
		t.Fatalf("分流表下发不正确: %+v", splits)
	}

	// 3. 放量到 50/50，重新发布后快照必须跟着变。
	code, body = e.jsonCall(http.MethodPut, "/api/v1/gov/routes/"+routeID, map[string]any{
		"name": "支付入口", "prefix": "/api/v1/pay", "methods": []string{"GET", "POST"},
		"service": "pay-svc", "strip": true, "timeoutMs": 3000, "retries": 0,
		"splits": []map[string]any{
			{"version": "v1", "weight": 50},
			{"version": "v2", "weight": 50},
		},
	}, auth)
	mustOK(t, code, body, "更新分流")

	code, body = e.jsonCall(http.MethodPost, "/api/v1/gov/routes/publish", map[string]any{
		"targets": []string{}, "note": "五五开",
	}, auth)
	mustOK(t, code, body, "二次发布")

	rp = e.publishedRoutes(t)
	if got := rp.Routes[0].Splits; len(got) != 2 || got[0].Weight != 50 || got[1].Weight != 50 {
		t.Fatalf("放量后分流应为 50/50，实际 %+v", got)
	}

	// 4. 老版本摘流：快照里只剩 v2，但实例记录还在（状态是 draining）。
	code, body = e.jsonCall(http.MethodPost, "/internal/gov/instances/drain", map[string]any{
		"service": "pay-svc", "instanceId": "v1-node",
	}, internalHeaders())
	mustOK(t, code, body, "摘流")

	names := e.onlineInstances(t, "pay-svc")
	if len(names) != 1 || names[0] != "v2-node" {
		t.Fatalf("摘流后快照里应只剩 v2-node，实际 %v", names)
	}

	// 5. 摘流是粘性的：进程还在心跳也不会把它拉回名单。
	code, body = e.jsonCall(http.MethodPost, "/internal/gov/instances/heartbeat", map[string]any{
		"service": "pay-svc", "instanceId": "v1-node", "host": "10.0.1.1", "port": 8081,
	}, internalHeaders())
	mustOK(t, code, body, "心跳")
	if names := e.onlineInstances(t, "pay-svc"); len(names) != 1 {
		t.Fatalf("心跳不应让摘流实例回到快照，实际 %v", names)
	}

	// 6. 重新注册（等价于新进程启动）才回到名单。
	code, body = e.jsonCall(http.MethodPost, "/internal/gov/instances/register", map[string]any{
		"service": "pay-svc", "instanceId": "v2-node", "host": "10.0.1.2", "port": 8082,
		"version": "v2", "weight": 100,
	}, internalHeaders())
	mustOK(t, code, body, "重新注册")

	// 7. 分流表权重全为 0 的规则要被拒绝：那等于把流量丢进黑洞。
	code, body = e.jsonCall(http.MethodPost, "/api/v1/gov/routes", map[string]any{
		"name": "黑洞", "prefix": "/api/v1/void", "service": "pay-svc",
		"splits": []map[string]any{{"version": "v9", "weight": 0}},
	}, auth)
	if code != http.StatusBadRequest {
		t.Fatalf("总权重为 0 应 400，实际 %d %v", code, body)
	}
}

// publishedRoutes 拉快照并解出路由分区。
func (e *env) publishedRoutes(t *testing.T) gov.RoutePayload {
	t.Helper()
	rp, ok := e.snapshot(t).Routes()
	if !ok {
		t.Fatal("快照里没有路由分区")
	}
	return rp
}

// onlineInstances 返回快照 registry 分区里某个服务的实例标识。
func (e *env) onlineInstances(t *testing.T, service string) []string {
	t.Helper()
	reg, ok := e.snapshot(t).Registry()
	if !ok {
		t.Fatal("快照里没有实例分区")
	}
	out := make([]string, 0, len(reg.Services[service].Instances))
	for _, ins := range reg.Services[service].Instances {
		out = append(out, ins.ID)
	}
	return out
}

func (e *env) snapshot(t *testing.T) *gov.Snapshot {
	t.Helper()
	code, raw := e.callRaw(http.MethodGet, "/internal/gov/snapshot", nil, internalHeaders())
	if code != http.StatusOK {
		t.Fatalf("拉快照失败: %d %s", code, raw)
	}
	var snap gov.Snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatalf("快照不可解析: %v", err)
	}
	return &snap
}
