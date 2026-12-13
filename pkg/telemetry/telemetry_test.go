package telemetry

import (
	"context"
	"testing"
	"time"
)

func TestTraceContext(t *testing.T) {
	if got := TraceID(context.Background()); got != "" {
		t.Fatalf("空 context 不该有 trace_id: %q", got)
	}
	ctx := WithTraceID(context.Background(), "trace-1")
	if got := TraceID(ctx); got != "trace-1" {
		t.Fatalf("trace_id 读写不一致: %q", got)
	}
	// 空 ID 不覆盖原值，避免下游把上游传来的链路号抹掉。
	ctx = WithTraceID(ctx, "")
	if got := TraceID(ctx); got != "trace-1" {
		t.Fatalf("空 ID 覆盖了原值: %q", got)
	}
}

func TestSnapshotSummarizesObservations(t *testing.T) {
	before := Snapshot()
	d := 5 * time.Millisecond

	ObserveHTTP("GET", "test-ok", "200", d)
	ObserveHTTP("GET", "test-fail", "500", d)
	ObserveDB("select", "success", d)
	ObserveDB("select", "not_found", d)
	ObserveDB("update", "error", d)
	ObserveOutbound("test-svc", "success", d)
	ObserveOutbound("test-svc", "http_5xx", d)

	after := Snapshot()
	if got := after.HTTP.Total - before.HTTP.Total; got != 2 {
		t.Fatalf("HTTP 总数应 +2，实际 +%d", got)
	}
	if got := after.HTTP.Success - before.HTTP.Success; got != 1 {
		t.Fatalf("HTTP 成功数应 +1，实际 +%d", got)
	}
	if got := after.HTTP.Failure - before.HTTP.Failure; got != 1 {
		t.Fatalf("HTTP 失败数应 +1，实际 +%d", got)
	}
	if after.HTTP.P95MS <= 0 {
		t.Fatalf("HTTP P95 应有值，实际 %v", after.HTTP.P95MS)
	}

	// not_found 是正常控制流，不算失败；只有真错误计入失败。
	if got := after.DB.Total - before.DB.Total; got != 3 {
		t.Fatalf("DB 总数应 +3，实际 +%d", got)
	}
	if got := after.DB.Success - before.DB.Success; got != 2 {
		t.Fatalf("DB 成功数应 +2（含 not_found），实际 +%d", got)
	}
	if got := after.DB.Failure - before.DB.Failure; got != 1 {
		t.Fatalf("DB 失败数应 +1，实际 +%d", got)
	}

	if got := after.Outbound.Total - before.Outbound.Total; got != 2 {
		t.Fatalf("出站总数应 +2，实际 +%d", got)
	}
	if got := after.Outbound.Success - before.Outbound.Success; got != 1 {
		t.Fatalf("出站成功数应 +1，实际 +%d", got)
	}
	if got := after.Outbound.Failure - before.Outbound.Failure; got != 1 {
		t.Fatalf("出站失败数应 +1，实际 +%d", got)
	}
}
