package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MITEZ360/tenon/pkg/telemetry"
)

func TestGetJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Caller-Service") == "" {
			t.Error("缺少调用方标识头")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]string{"name": "tenon"}})
	}))
	defer srv.Close()

	c := New(Options{Service: "demo", Direct: srv.URL, Timeout: time.Second})
	var out struct {
		Data map[string]string `json:"data"`
	}
	if err := c.Get(context.Background(), "/ping", &out); err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	if out.Data["name"] != "tenon" {
		t.Fatalf("响应解析异常: %+v", out)
	}
}

func TestRetryOnServerError(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&hits, 1) < 3 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"code":50000}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	c := New(Options{Service: "demo", Direct: srv.URL, Retries: 2, Timeout: time.Second})
	if err := c.Get(context.Background(), "/retry", nil); err != nil {
		t.Fatalf("重试后应成功: %v", err)
	}
	if hits != 3 {
		t.Fatalf("期望请求 3 次，实际 %d", hits)
	}
}

func TestNoRetryOnClientError(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"code":40000,"message":"参数错误"}`))
	}))
	defer srv.Close()

	c := New(Options{Service: "demo", Direct: srv.URL, Retries: 3, Timeout: time.Second})
	err := c.Get(context.Background(), "/bad", nil)
	var ce *Error
	if !errors.As(err, &ce) || ce.Status != http.StatusBadRequest {
		t.Fatalf("应返回 400 业务错误，实际 %v", err)
	}
	if hits != 1 {
		t.Fatalf("4xx 不应重试，实际请求 %d 次", hits)
	}
}

func TestBreakerOpen(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	c := New(Options{
		Service: "demo", Direct: srv.URL, Retries: 0, Timeout: 300 * time.Millisecond,
		BreakerEnabled: true, MaxFailed: 3, Interval: 60, BreakerTimeout: 60,
	})
	var lastErr error
	for i := 0; i < 5; i++ {
		lastErr = c.Get(context.Background(), "/boom", nil)
	}
	if !errors.Is(lastErr, http.ErrServerClosed) && !strings.Contains(lastErr.Error(), "circuit breaker") {
		t.Fatalf("熔断后应返回熔断错误，实际 %v", lastErr)
	}
}

func TestResolveFromRegistry(t *testing.T) {
	c := New(Options{Service: "tenon-core", Timeout: time.Second})
	if err := c.Get(context.Background(), "/ping", nil); err == nil {
		t.Fatal("未配置注册表与直连地址时应报错")
	}
}

func TestTracePropagation(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("X-Trace-Id")
	}))
	defer srv.Close()

	c := New(Options{Service: "demo", Direct: srv.URL, Timeout: time.Second})
	ctx := WithTraceID(context.Background(), "trace-123")
	if err := c.Get(ctx, "/trace", nil); err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	if got != "trace-123" {
		t.Fatalf("链路标识未透传: %q", got)
	}
}

func TestOutboundMetrics(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer ok.Close()
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer bad.Close()

	before := telemetry.Snapshot().Outbound
	c1 := New(Options{Service: "metrics-ok", Direct: ok.URL, Timeout: time.Second})
	if err := c1.Get(context.Background(), "/ok", nil); err != nil {
		t.Fatalf("成功请求失败: %v", err)
	}
	c2 := New(Options{Service: "metrics-bad", Direct: bad.URL, Timeout: time.Second})
	if err := c2.Get(context.Background(), "/bad", nil); err == nil {
		t.Fatal("500 应返回错误")
	}

	after := telemetry.Snapshot().Outbound
	if got := after.Count - before.Count; got != 2 {
		t.Fatalf("出站总数应 +2，实际 +%d", got)
	}
	if got := after.Successes - before.Successes; got != 1 {
		t.Fatalf("出站成功数应 +1，实际 +%d", got)
	}
	if got := after.Failures - before.Failures; got != 1 {
		t.Fatalf("出站失败数应 +1，实际 +%d", got)
	}
}

// TestOutboundTraceparent 下游调用必须带 W3C traceparent：这是跨系统
// 唯一被 APM / Collector 识别的关联字段，只发自定义头等于链路在边界断掉。
func TestOutboundTraceparent(t *testing.T) {
	const traceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("traceparent")
		_, _ = w.Write([]byte(`{"code":0}`))
	}))
	defer srv.Close()

	c := New(Options{Service: "demo", Direct: srv.URL, Timeout: time.Second})
	const spanID = "b7ad6b7169203331"
	ctx := telemetry.WithSpan(context.Background(), traceID, spanID, "00")
	var out map[string]any
	if err := c.Get(ctx, "/ping", &out); err != nil {
		t.Fatalf("请求失败: %v", err)
	}

	parts := strings.Split(got, "-")
	if len(parts) != 4 || parts[0] != "00" || parts[1] != traceID || parts[3] != "00" {
		t.Fatalf("traceparent 格式不对: %q", got)
	}
	// W3C 的 parent-id 是「发起这次调用的 span」，必须复用当前请求的 span，
	// 不能每次新生成——否则下游看到的父子关系是假的。
	if parts[2] != spanID {
		t.Fatalf("parent-id 应为当前 span %s，实际 %q", spanID, parts[2])
	}
}

// TestOutboundSkipsNonStandardTrace 非 32 位十六进制的内部链路号不发 traceparent：
// 下游会判为无效并重启追踪，比不发更糟。
func TestOutboundSkipsNonStandardTrace(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("traceparent")
		_, _ = w.Write([]byte(`{"code":0}`))
	}))
	defer srv.Close()

	c := New(Options{Service: "demo", Direct: srv.URL, Timeout: time.Second})
	ctx := telemetry.WithTraceID(context.Background(), "gw-20261213-abc")
	var out map[string]any
	if err := c.Get(ctx, "/ping", &out); err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	if got != "" {
		t.Fatalf("非标准链路号不应发 traceparent，实际 %q", got)
	}
}
