package middleware

import (
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// TestParseTraceparent 锁定 W3C 的段位：trace-id 是第 2 段（32 位），
// parent-id 是第 3 段（16 位）。历史实现取了第 3 段，于是本系统记下的
// “trace_id” 其实是上游的 span_id——两个系统各自成链，永远对不上，
// 而且运行时不会报任何错。
func TestParseTraceparent(t *testing.T) {
	const (
		valid   = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
		traceID = "4bf92f3577b34da6a3ce929d0e0e4736"
		spanID  = "00f067aa0ba902b7"
	)
	cases := []struct {
		name   string
		header string
		ok     bool
	}{
		{"规范示例", valid, true},
		{"未采样示例", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-00", true},
		{"空值", "", false},
		{"段数不足", "00-4bf92f3577b34da6a3ce929d0e0e4736", false},
		{"trace-id 全零", "00-00000000000000000000000000000000-00f067aa0ba902b7-01", false},
		{"parent-id 全零", "00-4bf92f3577b34da6a3ce929d0e0e4736-0000000000000000-01", false},
		{"大写十六进制", "00-4BF92F3577B34DA6A3CE929D0E0E4736-00f067aa0ba902b7-01", false},
		{"非法版本", "ff-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01", false},
		{"非十六进制字符", "00-4bf92f3577b34da6a3ce929d0e0e47zz-00f067aa0ba902b7-01", false},
		{"flags 非十六进制", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-zz", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotTrace, gotParent, gotFlags, ok := ParseTraceparent(tc.header)
			if ok != tc.ok {
				t.Fatalf("有效性应为 %v，实际 %v", tc.ok, ok)
			}
			if !ok {
				return
			}
			if gotTrace != traceID {
				t.Fatalf("trace-id 应取第 2 段 %s，实际 %s", traceID, gotTrace)
			}
			if gotParent != spanID {
				t.Fatalf("parent-id 应取第 3 段 %s，实际 %s", spanID, gotParent)
			}
			if len(gotFlags) != 2 {
				t.Fatalf("trace-flags 应为两位十六进制，实际 %q", gotFlags)
			}
		})
	}
}

// TestTraceReusesUpstreamTraceID 入站复用上游链路号，并把它回写到响应头，
// 让调用方（网关、APM、前端）看到的是同一个值。
func TestTraceReusesUpstreamTraceID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const (
		traceID = "4bf92f3577b34da6a3ce929d0e0e4736"
		spanID  = "00f067aa0ba902b7"
	)

	var gotTrace, gotParent string
	e := gin.New()
	e.Use(Trace())
	e.GET("/x", func(c *gin.Context) {
		gotTrace = c.GetString("trace_id")
		gotParent = c.GetString("parent_span_id")
		c.Status(http.StatusOK)
	})

	req := newRequest(http.MethodGet, "/x")
	req.Header.Set("traceparent", "00-"+traceID+"-"+spanID+"-01")
	w := serve(e, req)

	if w.Header().Get("X-Trace-Id") != traceID {
		t.Fatalf("响应头应回写上游 trace-id，实际 %q", w.Header().Get("X-Trace-Id"))
	}
	// 每个请求必须有自己的 span-id，且与上游 parent 区分开
	if span := w.Header().Get("X-Span-Id"); span == "" || span == spanID || len(span) != 16 {
		t.Fatalf("应生成自己的 16 位 span-id，实际 %q", span)
	}
	if gotTrace != traceID {
		t.Fatalf("trace_id 应为 %s，实际 %s", traceID, gotTrace)
	}
	if gotTrace == spanID {
		t.Fatal("trace_id 不能是 parent-id（历史 bug 的形态）")
	}
	if gotParent != spanID {
		t.Fatalf("parent_span_id 应保留上游 span-id %s，实际 %s", spanID, gotParent)
	}
}

// TestTraceRejectsInvalidTraceparent 非法头一律重新生成，不把垃圾值带进链路。
func TestTraceRejectsInvalidTraceparent(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var gotTrace string
	e := gin.New()
	e.Use(Trace())
	e.GET("/x", func(c *gin.Context) {
		gotTrace = c.GetString("trace_id")
		c.Status(http.StatusOK)
	})

	req := newRequest(http.MethodGet, "/x")
	req.Header.Set("traceparent", "00-00000000000000000000000000000000-00f067aa0ba902b7-01")
	w := serve(e, req)

	if gotTrace == "" || gotTrace == "00000000000000000000000000000000" {
		t.Fatalf("非法 traceparent 应触发重新生成，实际 %q", gotTrace)
	}
	if w.Header().Get("X-Trace-Id") != gotTrace {
		t.Fatal("响应头应与实际使用的 trace_id 一致")
	}
}

// TestTracePrefersInternalHeader 自家网关的 X-Trace-Id 优先于 traceparent：
// 内部约定可能不是 32 位十六进制，不能被 W3C 解析失败覆盖掉。
func TestTracePrefersInternalHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var gotTrace string
	e := gin.New()
	e.Use(Trace())
	e.GET("/x", func(c *gin.Context) {
		gotTrace = c.GetString("trace_id")
		c.Status(http.StatusOK)
	})

	req := newRequest(http.MethodGet, "/x")
	req.Header.Set("X-Trace-Id", "gw-20261213-abc")
	req.Header.Set("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	serve(e, req)

	if gotTrace != "gw-20261213-abc" {
		t.Fatalf("应优先内部头，实际 %q", gotTrace)
	}
}

// TestAccessLogEmitsTraceFields 访问日志是本轮加了 span_id / trace_flags 的地方，
// 若装配漏了字段，日志里就只有 trace_id，链路仍然断在半路。
func TestAccessLogEmitsTraceFields(t *testing.T) {
	gin.SetMode(gin.TestMode)
	core, logs := observer.New(zapcore.DebugLevel)
	e := gin.New()
	e.Use(Trace(), AccessLog(zap.New(core), time.Second))
	e.GET("/api/v1/demo", okHandler)

	req := newRequest(http.MethodGet, "/api/v1/demo")
	req.Header.Set("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	serve(e, req)

	if logs.Len() != 1 {
		t.Fatalf("应输出一条访问日志，实际 %d", logs.Len())
	}
	ctx := logs.All()[0].ContextMap()
	for _, key := range []string{"trace_id", "span_id", "trace_flags"} {
		if v, ok := ctx[key].(string); !ok || v == "" {
			t.Fatalf("访问日志缺少 %s，实际 %v", key, ctx)
		}
	}
	if ctx["trace_id"] != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Fatalf("访问日志应复用上游 trace-id，实际 %v", ctx["trace_id"])
	}
	if ctx["trace_flags"] != "01" {
		t.Fatalf("trace_flags 应为 01，实际 %v", ctx["trace_flags"])
	}
}
