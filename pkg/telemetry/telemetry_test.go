package telemetry

import (
	"context"
	"database/sql"
	"runtime"
	"testing"
	"time"

	_ "github.com/glebarez/sqlite"
	"github.com/prometheus/client_golang/prometheus"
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

	ObserveHTTP("GET", "test-ok", 200, d)
	ObserveHTTP("GET", "test-fail", 500, d)
	ObserveDB("select", "", d)
	ObserveDB("select", "", d)
	ObserveDB("update", "*gorm.DBError", d)
	ObserveOutbound("test-svc", "GET", 200, "", d)
	ObserveOutbound("test-svc", "POST", 503, "", d)

	after := Snapshot()
	if got := after.HTTP.Count - before.HTTP.Count; got != 2 {
		t.Fatalf("HTTP 总数应 +2，实际 +%d", got)
	}
	if got := after.HTTP.Successes - before.HTTP.Successes; got != 1 {
		t.Fatalf("HTTP 成功数应 +1，实际 +%d", got)
	}
	if got := after.HTTP.Failures - before.HTTP.Failures; got != 1 {
		t.Fatalf("HTTP 失败数应 +1，实际 +%d", got)
	}
	if after.HTTP.P95Ms <= 0 {
		t.Fatalf("HTTP P95 应有值，实际 %v", after.HTTP.P95Ms)
	}

	// not_found 是正常控制流，不算失败；只有真错误计入失败。
	if got := after.DB.Count - before.DB.Count; got != 3 {
		t.Fatalf("DB 总数应 +3，实际 +%d", got)
	}
	if got := after.DB.Successes - before.DB.Successes; got != 2 {
		t.Fatalf("DB 成功数应 +2（含 not_found），实际 +%d", got)
	}
	if got := after.DB.Failures - before.DB.Failures; got != 1 {
		t.Fatalf("DB 失败数应 +1，实际 +%d", got)
	}

	if got := after.Outbound.Count - before.Outbound.Count; got != 2 {
		t.Fatalf("出站总数应 +2，实际 +%d", got)
	}
	if got := after.Outbound.Successes - before.Outbound.Successes; got != 1 {
		t.Fatalf("出站成功数应 +1，实际 +%d", got)
	}
	if got := after.Outbound.Failures - before.Outbound.Failures; got != 1 {
		t.Fatalf("出站失败数应 +1，实际 +%d", got)
	}
}

// TestSpanContextCarriesW3CFields 链路上下文按 OTel Logs Data Model 存三个字段，
// 且生成的值满足 W3C 的段长与字符集。
func TestSpanContextCarriesW3CFields(t *testing.T) {
	traceID, spanID := NewTraceID(), NewSpanID()
	if !IsTraceID(traceID) {
		t.Fatalf("生成的 trace-id 不合规: %q", traceID)
	}
	if len(spanID) != 16 {
		t.Fatalf("span-id 应为 16 位十六进制，实际 %q", spanID)
	}
	ctx := WithSpan(context.Background(), traceID, spanID, "00")
	if TraceID(ctx) != traceID || SpanID(ctx) != spanID || TraceFlags(ctx) != "00" {
		t.Fatalf("上下文未完整保存: %q %q %q", TraceID(ctx), SpanID(ctx), TraceFlags(ctx))
	}
	// 沿用旧入口时默认已采样：本进程不做头部采样，产出即代表可观测。
	legacy := WithTraceID(context.Background(), traceID)
	if TraceFlags(legacy) != "01" || SpanID(legacy) != "" {
		t.Fatalf("WithTraceID 应只设 trace 且 flags=01，实际 %q/%q", SpanID(legacy), TraceFlags(legacy))
	}
}

// TestIsTraceIDRejectsInvalid 全零与长度不符都无效：W3C 规定全零 trace-id 非法。
func TestIsTraceIDRejectsInvalid(t *testing.T) {
	for _, s := range []string{
		"", "00000000000000000000000000000000",
		"4bf92f3577b34da6a3ce929d0e0e473", "4BF92F3577B34DA6A3CE929D0E0E4736",
	} {
		if IsTraceID(s) {
			t.Fatalf("%q 不应被视为合法 trace-id", s)
		}
	}
}

// TestSpanAccessorsOnEmptyContext 没有链路的上下文（启动、后台任务）必须返回
// 空串而不是 panic：日志器每次打日志都会问一次。
func TestSpanAccessorsOnEmptyContext(t *testing.T) {
	ctx := context.Background()
	if TraceID(ctx) != "" || SpanID(ctx) != "" || TraceFlags(ctx) != "" {
		t.Fatal("空上下文不应有链路字段")
	}
	// 只有 trace 没有 span 时，SpanID 必须为空，不能凭空造一个
	if SpanID(WithTraceID(ctx, NewTraceID())) != "" {
		t.Fatal("未设置 span 时不应返回 span-id")
	}
}

// TestBuildInfoMetric info 系列指标值恒为 1，标签带版本与机房：
// 没有它，指标无法回答「这条曲线是哪个版本、哪个机房」。
func TestBuildInfoMetric(t *testing.T) {
	SetBuildInfo("1.2.3", "prod", "sh", "sh-a", "inst-1")

	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatalf("采集指标失败: %v", err)
	}
	for _, mf := range families {
		if mf.GetName() != BuildInfo {
			continue
		}
		for _, m := range mf.GetMetric() {
			if m.GetGauge().GetValue() != 1 {
				t.Fatalf("build_info 值应为 1，实际 %v", m.GetGauge().GetValue())
			}
			labels := map[string]string{}
			for _, lp := range m.GetLabel() {
				labels[lp.GetName()] = lp.GetValue()
			}
			if labels["version"] != "1.2.3" || labels["region"] != "sh" ||
				labels["zone"] != "sh-a" || labels["instance"] != "inst-1" {
				t.Fatalf("build_info 标签不全: %v", labels)
			}
			return
		}
	}
	t.Fatalf("未找到 %s 指标", BuildInfo)
}

// TestStandardRuntimeMetricsExposed 确认 Go / process 指标确实在默认注册表里。
//
// 这几项由 client_golang 的 DefaultRegisterer 自动挂载，不需要手动注册；
// 它们的存在与否直接决定「内存泄漏、goroutine 暴涨、CPU/RSS」能不能被采集到，
// 所以用指标名断言，而不是靠读代码猜。
func TestStandardRuntimeMetricsExposed(t *testing.T) {
	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatalf("采集指标失败: %v", err)
	}
	have := map[string]bool{}
	for _, mf := range families {
		have[mf.GetName()] = true
	}
	// Go 指标跨平台都有
	for _, name := range []string{
		"go_goroutines", "go_memstats_alloc_bytes", "go_memstats_heap_alloc_bytes",
		"go_gc_duration_seconds",
	} {
		if !have[name] {
			t.Fatalf("标准指标 %s 缺失：资源类问题将无法采集", name)
		}
	}
	// 进程指标依赖 procfs，只有 Linux 有；macOS/Windows 上不产出是预期行为，
	// 生产部署在 Linux，所以按平台断言，避免本地开发时误判为缺失。
	if runtime.GOOS == "linux" {
		for _, name := range []string{
			"process_cpu_seconds_total", "process_resident_memory_bytes", "process_open_fds",
		} {
			if !have[name] {
				t.Fatalf("Linux 上标准进程指标 %s 缺失", name)
			}
		}
	}
}

// TestMetricValueReadsStandardMetrics 管理端页面用 MetricValue 读 go_*，
// 这条路径必须真的能读到值，否则监控页会静默显示 0。
func TestMetricValueReadsStandardMetrics(t *testing.T) {
	if v := MetricValue("go_goroutines"); v <= 0 {
		t.Fatalf("go_goroutines 应大于 0，实际 %v", v)
	}
	if v := MetricValue("no_such_metric_for_test"); v != 0 {
		t.Fatalf("不存在的指标应返回 0，实际 %v", v)
	}
}

// TestDBPoolCollector 连接池指标要能被 Gather 到，且重复注册不 panic——
// 注册表是进程级全局状态，测试里每个用例都会起一个应用实例。
func TestDBPoolCollector(t *testing.T) {
	sqlDB, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	defer sqlDB.Close()
	sqlDB.SetMaxOpenConns(7)

	RegisterDBPool(sqlDB)
	RegisterDBPool(sqlDB) // 第二次调用必须幂等

	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatalf("采集指标失败: %v", err)
	}
	have := map[string]bool{}
	for _, mf := range families {
		have[mf.GetName()] = true
	}
	for _, name := range []string{
		"db_client_connection_count", "db_client_connection_limit", "db_client_connection_pending_requests",
	} {
		if !have[name] {
			t.Fatalf("连接池指标 %s 缺失", name)
		}
	}
}
