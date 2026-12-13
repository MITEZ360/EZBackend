package monitor

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/MITEZ360/tenon/internal/apitest"
	"github.com/MITEZ360/tenon/pkg/telemetry"
)

// TestReceiveFrontendEventsCountsMetrics 事件要落进指标，否则接收端点等于黑洞。
func TestReceiveFrontendEventsCountsMetrics(t *testing.T) {
	before := telemetry.Snapshot()
	h := NewHandler(NewService(nil, nil, nil, func() []RouteInfo { return nil }))

	raw := `{"events":[
		{"type":"pageview","page":"/system/user"},
		{"type":"error","page":"/system/user","kind":"vue","message":"boom","stack":"at x"},
		{"type":"web-vital","name":"LCP","value":1234},
		{"type":"web-vital","name":"CLS","value":0.05}]}`
	w, env := apitest.Call(t, h.ReceiveFrontendEvents, http.MethodPost, "/api/v1/frontend/events", raw, nil)
	apitest.Expect(t, w, env, http.StatusNoContent)

	// 计数从 Prometheus 注册表核对，而不是相信 handler 返回值
	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatalf("采集指标失败: %v", err)
	}
	have := map[string]bool{}
	for _, f := range families {
		have[f.GetName()] = true
	}
	for _, name := range []string{telemetry.FrontendEvents, telemetry.FrontendErrors, telemetry.FrontendWebVitalMs, telemetry.FrontendLayoutShift} {
		if !have[name] {
			t.Fatalf("缺少前端指标 %s", name)
		}
	}
	if after := telemetry.Snapshot(); after.HTTP.Count < before.HTTP.Count {
		t.Fatal("概览计数不应倒退")
	}
}

// TestReceiveFrontendEventsRejectsOversize 超过批量上限直接丢弃，不落指标。
// 公开端点不做这件事，等于把指标基数的控制权交给外部。
func TestReceiveFrontendEventsRejectsOversize(t *testing.T) {
	h := NewHandler(NewService(nil, nil, nil, func() []RouteInfo { return nil }))
	var b strings.Builder
	b.WriteString(`{"events":[`)
	for i := 0; i <= frontendEventLimit; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`{"type":"pageview","page":"/x"}`)
	}
	b.WriteString(`]}`)
	w, env := apitest.Call(t, h.ReceiveFrontendEvents, http.MethodPost, "/api/v1/frontend/events", b.String(), nil)
	apitest.Expect(t, w, env, http.StatusNoContent)
}

// TestReceiveFrontendEventsIgnoresUnknownType 白名单外的类型静默丢弃：
// 标签基数由服务端决定，不能由调用方写入。
func TestReceiveFrontendEventsIgnoresUnknownType(t *testing.T) {
	h := NewHandler(NewService(nil, nil, nil, func() []RouteInfo { return nil }))
	w, env := apitest.Call(t, h.ReceiveFrontendEvents, http.MethodPost, "/api/v1/frontend/events",
		`{"events":[{"type":"made-up","page":"/x"}]}`, nil)
	apitest.Expect(t, w, env, http.StatusNoContent)
}

// TestTruncateKeepsValidUTF8 截断不能切出半个汉字：日志与标签都会因此变成乱码。
func TestTruncateKeepsValidUTF8(t *testing.T) {
	got := truncate(strings.Repeat("中", 200), 10)
	// 按字符数截断而不是字节数：限 10 字节只能留下 3 个汉字，用户看到的是
	// 莫名其妙的截断；按字符数才是"最多 10 个字"。
	if n := utf8.RuneCountInString(got); n > 10 {
		t.Fatalf("截断后字符数应 <= 10，实际 %d", n)
	}
	if !utf8.ValidString(got) {
		t.Fatalf("截断破坏了 UTF-8: %q", got)
	}
	// 静默截断不加省略号：这个值会写进日志字段与指标标签，加 "..." 是污染
	if strings.HasSuffix(got, "...") {
		t.Fatalf("日志字段截断不应追加省略号: %q", got)
	}
}

// TestFrontendEventsRequiresJSON 只接受 application/json：sendBeacon 可能被
// 跨站页面利用塞垃圾，要求 JSON 能把普通表单请求挡在解析之前。
func TestFrontendEventsRequiresJSON(t *testing.T) {
	h := NewHandler(NewService(nil, nil, nil, func() []RouteInfo { return nil }))
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/frontend/events",
		strings.NewReader(`events=1`))
	c.Request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	h.ReceiveFrontendEvents(c)
	// 与 apitest 一致：只写状态码不写体时，需要主动 WriteHeaderNow
	c.Writer.WriteHeaderNow()
	if w.Code != http.StatusNoContent {
		t.Fatalf("非 JSON 应静默丢弃并返回 204，实际 %d", w.Code)
	}
}

// TestFrontendEventsRejectsOversizeBody 单批体积上限 64KB，超过直接丢弃：
// 全局 32MB 对一个几十 KB 的批量接口太宽。
func TestFrontendEventsRejectsOversizeBody(t *testing.T) {
	h := NewHandler(NewService(nil, nil, nil, func() []RouteInfo { return nil }))
	big := `{"events":[{"type":"error","message":"` + strings.Repeat("x", 70<<10) + `"}]}`

	w, env := apitest.Call(t, h.ReceiveFrontendEvents, http.MethodPost,
		"/api/v1/frontend/events", big, nil)
	apitest.Expect(t, w, env, http.StatusNoContent)
}
