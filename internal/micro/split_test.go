package micro

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/pkg/gov"
)

// labelUpstream 是一个会自报身份的假上游，用来判断流量去了哪个版本。
func labelUpstream(t *testing.T, label string, delay time.Duration) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	calls := &atomic.Int64{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		if delay > 0 {
			time.Sleep(delay)
		}
		_, _ = io.WriteString(w, label)
	}))
	t.Cleanup(srv.Close)
	return srv, calls
}

// call 通过真实 HTTP 服务发一次请求，返响应码与响应体。
func call(t *testing.T, gw *Gateway, method, path, body string) (int, string) {
	t.Helper()
	e := gin.New()
	e.Any("/api/*path", gw.Handler())
	e.NoRoute(func(c *gin.Context) { c.Status(http.StatusNotFound) })
	srv := httptest.NewServer(e)
	defer srv.Close()

	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, srv.URL+path, reader)
	if err != nil {
		t.Fatalf("构造请求失败: %v", err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// TestGatewaySplitByVersionWeight 90/10 的分流在 100 个请求里必须正好是 90/10。
//
// 断言精确值而不是区间：平滑加权轮询是确定性的，区间断言会把"偶尔漂到
// 70/30 也不会红"的退化放过去，而灰度恰恰是靠比例说话的。
func TestGatewaySplitByVersionWeight(t *testing.T) {
	v1, _ := labelUpstream(t, "v1", 0)
	v2, _ := labelUpstream(t, "v2", 0)

	gw := newGW(t, config.Micro{})
	err := gw.ApplySnapshot(snapshotOf(t,
		[]gov.Route{{
			ID: "r1", Name: "灰度", Prefix: "/api", Service: "svc", Weight: 100,
			Splits: []gov.Split{{Version: "v1", Weight: 90}, {Version: "v2", Weight: 10}},
		}},
		map[string][]gov.Instance{"svc": {
			{ID: "a", Addr: addrOf(v1), Version: "v1", Weight: 100},
			{ID: "b", Addr: addrOf(v2), Version: "v2", Weight: 100},
		}},
	))
	if err != nil {
		t.Fatal(err)
	}

	count := map[string]int{}
	for i := 0; i < 100; i++ {
		code, body := call(t, gw, http.MethodGet, "/api/x", "")
		if code != http.StatusOK {
			t.Fatalf("第 %d 次请求失败: %d %s", i, code, body)
		}
		count[body]++
	}
	if count["v1"] != 90 || count["v2"] != 10 {
		t.Fatalf("100 次应为 90/10，实际 %v", count)
	}
}

// TestGatewaySplitFallsBackWhenVersionEmpty 灰度批次还没起来时，它的份额要退回稳定版本。
//
// 若直接按配置比例选，10% 的请求会打到空集合上变成 503——发布期间
// 用户看到的就是间歇性报错，而运维只会觉得"新版本还没起就出问题了"。
func TestGatewaySplitFallsBackWhenVersionEmpty(t *testing.T) {
	v1, _ := labelUpstream(t, "v1", 0)
	gw := newGW(t, config.Micro{})
	err := gw.ApplySnapshot(snapshotOf(t,
		[]gov.Route{{
			ID: "r1", Prefix: "/api", Service: "svc", Weight: 100,
			Splits: []gov.Split{{Version: "v1", Weight: 90}, {Version: "v3", Weight: 10}},
		}},
		map[string][]gov.Instance{"svc": {
			{ID: "a", Addr: addrOf(v1), Version: "v1", Weight: 100},
		}},
	))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 30; i++ {
		code, body := call(t, gw, http.MethodGet, "/api/x", "")
		if code != http.StatusOK || body != "v1" {
			t.Fatalf("第 %d 次应回落到 v1，实际 %d %q", i, code, body)
		}
	}
}

// TestGatewaySplitNoInstances 所有分流版本都没有实例时才是 503。
func TestGatewaySplitNoInstances(t *testing.T) {
	gw := newGW(t, config.Micro{})
	err := gw.ApplySnapshot(snapshotOf(t,
		[]gov.Route{{
			ID: "r1", Prefix: "/api", Service: "svc", Weight: 100,
			Splits: []gov.Split{{Version: "v9", Weight: 100}},
		}},
		map[string][]gov.Instance{"svc": {}},
	))
	if err != nil {
		t.Fatal(err)
	}
	if code, body := call(t, gw, http.MethodGet, "/api/x", ""); code != http.StatusServiceUnavailable {
		t.Fatalf("无可用实例应 503，实际 %d %s", code, body)
	}
}

// TestGatewaySplitOverridesVersion 分流表与单值版本同时下发时以分流表为准。
func TestGatewaySplitOverridesVersion(t *testing.T) {
	v1, _ := labelUpstream(t, "v1", 0)
	v2, _ := labelUpstream(t, "v2", 0)
	gw := newGW(t, config.Micro{})
	err := gw.ApplySnapshot(snapshotOf(t,
		[]gov.Route{{
			ID: "r1", Prefix: "/api", Service: "svc", Version: "v1", Weight: 100,
			Splits: []gov.Split{{Version: "v2", Weight: 100}},
		}},
		map[string][]gov.Instance{"svc": {
			{ID: "a", Addr: addrOf(v1), Version: "v1", Weight: 100},
			{ID: "b", Addr: addrOf(v2), Version: "v2", Weight: 100},
		}},
	))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		code, body := call(t, gw, http.MethodGet, "/api/x", "")
		if code != http.StatusOK || body != "v2" {
			t.Fatalf("应以分流表为准走 v2，实际 %d %q", code, body)
		}
	}
}

// TestGatewayRetriesOnlyBodyless 只有不带请求体的方法才重试。
//
// 老实例被摘掉后网关还攥着失效连接，重试是消掉这段 502 窗口的唯一手段；
// 但重试要重放请求体，而 ReverseProxy 第一次转发时已经把 Body 读干并关闭，
// 对 POST 重试等于把"下单"重发成"下空单"。
func TestGatewayRetriesOnlyBodyless(t *testing.T) {
	live, liveCalls := labelUpstream(t, "ok", 0)
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	deadAddr := addrOf(dead)
	dead.Close() // 立刻失联，模拟"进程已被杀掉但实例表还没更新"

	newSnapshot := func() *gov.Snapshot {
		return snapshotOf(t,
			[]gov.Route{{ID: "r1", Prefix: "/api", Service: "svc", Weight: 100, Retries: 0}},
			map[string][]gov.Instance{"svc": {
				{ID: "dead", Addr: deadAddr, Weight: 100},
				{ID: "live", Addr: addrOf(live), Weight: 100},
			}},
		)
	}

	t.Run("GET 会重试到活实例", func(t *testing.T) {
		gw := newGW(t, config.Micro{})
		if err := gw.ApplySnapshot(newSnapshot()); err != nil {
			t.Fatal(err)
		}
		code, body := call(t, gw, http.MethodGet, "/api/x", "")
		if code != http.StatusOK || body != "ok" {
			t.Fatalf("GET 应重试成功，实际 %d %q", code, body)
		}
	})

	t.Run("POST 不重试", func(t *testing.T) {
		before := liveCalls.Load()
		gw := newGW(t, config.Micro{})
		if err := gw.ApplySnapshot(newSnapshot()); err != nil {
			t.Fatal(err)
		}
		code, _ := call(t, gw, http.MethodPost, "/api/x", `{"a":1}`)
		if code == http.StatusOK {
			t.Fatal("带请求体的 POST 不应被重试到另一个实例")
		}
		if liveCalls.Load() != before {
			t.Fatal("活实例不应收到被重试的 POST")
		}
	})
}

// TestRetriesFor 重试次数的折算规则。
func TestRetriesFor(t *testing.T) {
	get, _ := http.NewRequest(http.MethodGet, "http://x/", nil)
	post, _ := http.NewRequest(http.MethodPost, "http://x/", strings.NewReader("{}"))
	head, _ := http.NewRequest(http.MethodHead, "http://x/", nil)
	cases := []struct {
		name string
		req  *http.Request
		cfg  int
		want int
	}{
		{"GET 未配置走默认", get, 0, defaultRetries},
		{"GET 配置 1", get, 1, 1},
		{"GET 配置 9 截到 3", get, 9, 3},
		{"HEAD 未配置走默认", head, 0, defaultRetries},
		{"POST 一律不重试", post, 3, 0},
		{"负值按 0", get, -1, 0},
	}
	for _, c := range cases {
		if got := retriesFor(c.req, c.cfg); got != c.want {
			t.Fatalf("%s: 期望 %d，实际 %d", c.name, c.want, got)
		}
	}
}
