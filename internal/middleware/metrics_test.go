package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/MITEZ360/tenon/pkg/telemetry"
)

func TestTraceReachesRequestContext(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var seen string
	r := gin.New()
	r.Use(Trace())
	r.GET("/trace-context", func(c *gin.Context) {
		seen = telemetry.TraceID(c.Request.Context())
		c.Status(http.StatusOK)
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/trace-context", nil)
	req.Header.Set("X-Trace-Id", "trace-from-upstream")
	r.ServeHTTP(w, req)

	if seen != "trace-from-upstream" {
		t.Fatalf("请求 context 没拿到上游 trace_id: %q", seen)
	}
	if got := w.Header().Get("X-Trace-Id"); got != "trace-from-upstream" {
		t.Fatalf("响应头没回写 trace_id: %q", got)
	}
}

func TestMetricsCountsRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	before := telemetry.Snapshot().HTTP.Total
	r := gin.New()
	r.Use(Metrics())
	r.GET("/telemetry-metrics-test", func(c *gin.Context) { c.Status(http.StatusOK) })

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/telemetry-metrics-test", nil))

	if w.Code != http.StatusOK {
		t.Fatalf("请求未成功: %d", w.Code)
	}
	if got := telemetry.Snapshot().HTTP.Total - before; got != 1 {
		t.Fatalf("请求量应 +1，实际 +%d", got)
	}
}
