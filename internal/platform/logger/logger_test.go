package logger

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
	gormlogger "gorm.io/gorm/logger"

	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/pkg/telemetry"
)

func TestGormTraceRecordsMetricsAndTraceID(t *testing.T) {
	core, logs := observer.New(zap.DebugLevel)
	gl := &gormLogger{zap: zap.New(core), level: gormlogger.Info, slow: time.Millisecond}
	ctx := telemetry.WithTraceID(context.Background(), "trace-sql")
	before := telemetry.Snapshot().DB

	gl.Trace(ctx, time.Now().Add(-10*time.Millisecond), func() (string, int64) {
		return "SELECT * FROM sys_user", 1
	}, nil)

	after := telemetry.Snapshot().DB
	if after.Count != before.Count+1 || after.Successes != before.Successes+1 {
		t.Fatalf("数据库指标未记录: before=%+v after=%+v", before, after)
	}
	if after.P95Ms <= 0 {
		t.Fatalf("数据库 P95 应有值: %v", after.P95Ms)
	}
	entries := logs.All()
	if len(entries) != 1 {
		t.Fatalf("应写一条 SQL 日志，实际 %d 条", len(entries))
	}
	if got := entries[0].ContextMap()["trace_id"]; got != "trace-sql" {
		t.Fatalf("SQL 日志没带 trace_id: %v", got)
	}
}

func TestGormTraceSilentStillRecordsMetrics(t *testing.T) {
	gl := &gormLogger{zap: zap.NewNop(), level: gormlogger.Silent, slow: time.Millisecond}
	before := telemetry.Snapshot().DB.Count
	gl.Trace(context.Background(), time.Now(), func() (string, int64) {
		return "UPDATE sys_user SET status = ?", 1
	}, nil)
	if got := telemetry.Snapshot().DB.Count - before; got != 1 {
		t.Fatalf("silent 模式也要记指标，实际 +%d", got)
	}
}

func TestSQLOperation(t *testing.T) {
	cases := map[string]string{
		"SELECT 1":               "select",
		"  insert into t values": "insert",
		"UPDATE t SET x = 1":     "update",
		"delete from t":          "delete",
		"PRAGMA table_info(t)":   "other",
	}
	for sql, want := range cases {
		if got := sqlOperation(sql); got != want {
			t.Fatalf("sqlOperation(%q) = %q，期望 %q", sql, got, want)
		}
	}
}

// TestFromCarriesTraceID 链路字段由 From 统一注入，业务不需要手写。
// 这个字段是采集端把「一次请求的所有日志」串起来的唯一依据，写错或写漏
// 都不会报错，只会在排查时表现为「日志缺了一段」。
func TestFromCarriesTraceID(t *testing.T) {
	var buf bytes.Buffer
	core := zapcore.NewCore(zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()),
		zapcore.AddSync(&buf), zapcore.DebugLevel)
	l := zap.New(core)
	defaultLogger.Store(l)
	t.Cleanup(func() { defaultLogger.Store(nil) })

	ctx := telemetry.WithTraceID(context.Background(), "tr-abc")
	From(ctx).Info("hello")

	if got := buf.String(); !strings.Contains(got, `"trace_id":"tr-abc"`) {
		t.Fatalf("日志应带 trace_id，实际 %s", got)
	}
}

// TestFromWithoutTraceID 没有链路的场景（后台任务、启动阶段）不应写空字段，
// 也不应 panic。
func TestFromWithoutTraceID(t *testing.T) {
	var buf bytes.Buffer
	core := zapcore.NewCore(zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()),
		zapcore.AddSync(&buf), zapcore.DebugLevel)
	defaultLogger.Store(zap.New(core))
	t.Cleanup(func() { defaultLogger.Store(nil) })

	From(context.Background()).Info("cron")
	if got := buf.String(); strings.Contains(got, "trace_id") {
		t.Fatalf("无链路时不应写 trace_id 字段，实际 %s", got)
	}
}

// TestFromBeforeInit 初始化之前的极早期日志不能 panic。
func TestFromBeforeInit(t *testing.T) {
	defaultLogger.Store(nil)
	From(context.Background()).Info("early")
}

// TestNewEmitsSemanticConventionFields 日志字段必须能被 OTel 采集端直接识别，
// 不需要写映射表：severity_text + severity_number 成对、body 而不是 msg、
// Resource 用 service.name / deployment.environment.name / service.instance.id。
func TestNewEmitsSemanticConventionFields(t *testing.T) {
	var buf bytes.Buffer
	// 直接用 New 会写文件；这里只验编码层，构造同样的 core 再包一层 severity
	core := severityNumberCore{zapcore.NewCore(
		zapcore.NewJSONEncoder(encoderConfig(false)),
		zapcore.AddSync(&buf), zapcore.DebugLevel)}
	l := zap.New(core, zap.Fields(resourceFields(Options{
		Service: "tenon", Env: "prod", Version: "1.2.3", Instance: "0f1e2d3c-0000-4000-8000-000000000000",
	})...))

	l.Warn("slow", zap.Float64("http.server.request.duration", 0.012))

	out := buf.String()
	for _, want := range []string{
		`"severity_text":"WARN"`,
		`"severity_number":13`,
		`"body":"slow"`,
		`"service.name":"tenon"`,
		`"service.version":"1.2.3"`,
		`"service.instance.id":"0f1e2d3c-0000-4000-8000-000000000000"`,
		`"deployment.environment.name":"production"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("缺少标准字段 %s，实际 %s", want, out)
		}
	}
	if strings.Contains(out, `"msg"`) || strings.Contains(out, `"level"`) {
		t.Fatalf("不应再输出 msg/level 旧键，实际 %s", out)
	}
}

// TestSeverityNumberRanges 严重度数值必须落在 Data Model 规定的区间内，
// 且低级别取区间最小值（官方文档对 Zap 的明确指引）。
//
// Fatal 不走 Log() 验证：zap 的 Fatal 级别带退出钩子，测试会直接终止进程。
// 对它的映射用常量断言即可。
func TestSeverityNumberRanges(t *testing.T) {
	for lvl, want := range map[zapcore.Level]int{
		zapcore.DebugLevel: 5, zapcore.InfoLevel: 9, zapcore.WarnLevel: 13, zapcore.ErrorLevel: 17,
	} {
		var buf bytes.Buffer
		core := severityNumberCore{zapcore.NewCore(
			zapcore.NewJSONEncoder(encoderConfig(false)), zapcore.AddSync(&buf), zapcore.DebugLevel)}
		zap.New(core).Log(lvl, "x")
		if !strings.Contains(buf.String(), `"severity_number":`+strconv.Itoa(want)) {
			t.Fatalf("级别 %s 应映射为 %d，实际 %s", lvl, want, buf.String())
		}
	}
	if severityNumbers[zapcore.FatalLevel] != 21 || severityNumbers[zapcore.PanicLevel] != 21 {
		t.Fatalf("FATAL 区间最小值应为 21，实际 %d/%d",
			severityNumbers[zapcore.FatalLevel], severityNumbers[zapcore.PanicLevel])
	}
}

// TestErrorFieldsSplitsTypeAndMessage 错误要拆成三件套，不能只塞一个字符串：
// 按 exception.type 聚合才能回答「最近新增了哪类异常」。
//
// 用 exception.* 而不是 error.*：语义约定把 error.type 留给 HTTP/RPC 的错误分类，
// 异常本身属 exception 命名空间。写成 error.* 采集端的异常聚合规则匹配不到。
func TestErrorFieldsSplitsTypeAndMessage(t *testing.T) {
	fields := ErrorFields(&strconv.NumError{Func: "Atoi", Num: "x", Err: strconv.ErrSyntax})
	m := map[string]string{}
	for _, f := range fields {
		m[f.Key] = f.String
	}
	if m["exception.type"] == "" || !strings.Contains(m["exception.type"], "NumError") {
		t.Fatalf("exception.type 应为错误类型名，实际 %q", m["exception.type"])
	}
	if m["exception.message"] == "" {
		t.Fatal("exception.message 不能为空")
	}
	if ErrorFields(nil) != nil {
		t.Fatal("nil error 不应产生字段")
	}
}

// TestDeploymentEnvironmentMapping 环境名要映射到 well-known 值：
// 规范要求有匹配值时 MUST 使用它，自造 "prod" 会让采集端过滤失效。
func TestDeploymentEnvironmentMapping(t *testing.T) {
	cases := map[string]string{
		"prod": "production", "production": "production",
		"dev": "development", "test": "test", "staging": "staging",
		"custom": "custom",
	}
	for in, want := range cases {
		if got := deploymentEnvironment(in); got != want {
			t.Fatalf("%s 应映射为 %s，实际 %s", in, want, got)
		}
	}
}

// TestNewWritesSemanticFields 端到端验一次 New 的真实装配：
// 前面的字段测试是手工拼 core，绕过了 New；若 resourceFields 或 severity core
// 没有真的接进 New，那些测试照样绿，而线上日志依然缺字段。
func TestNewWritesSemanticFields(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Log{Dir: dir, Filename: "t.log", Format: "json", Level: "debug", Console: false}
	l, err := New(Options{Config: cfg, Service: "tenon", Env: "prod", Version: "9.9.9", Instance: "inst-1"})
	if err != nil {
		t.Fatalf("创建日志器失败: %v", err)
	}
	_ = l.Sync()
	l.Error("boom")

	data, err := os.ReadFile(filepath.Join(dir, "t.log"))
	if err != nil {
		t.Fatalf("读取日志文件失败: %v", err)
	}
	for _, want := range []string{
		`"severity_text":"ERROR"`, `"severity_number":17`, `"body":"boom"`,
		`"service.name":"tenon"`, `"service.instance.id":"inst-1"`,
		`"deployment.environment.name":"production"`,
	} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("New 产出的日志缺少 %s，实际 %s", want, data)
		}
	}
}

// TestResourceFieldsFallbacks 语义约定对缺省值有 MUST：service.name 必须退化
// 为 unknown_service:<进程名>，instance.id 必须存在（随机 UUID）。
func TestResourceFieldsFallbacks(t *testing.T) {
	m := map[string]string{}
	for _, f := range resourceFields(Options{}) {
		m[f.Key] = f.String
	}
	if !strings.HasPrefix(m["service.name"], "unknown_service") {
		t.Fatalf("service.name 空值应退化为 unknown_service，实际 %q", m["service.name"])
	}
	if m["service.instance.id"] == "" {
		t.Fatal("service.instance.id 不能为空")
	}
	// 两次生成应不同：每个进程一个实例标识
	other := map[string]string{}
	for _, f := range resourceFields(Options{}) {
		other[f.Key] = f.String
	}
	if other["service.instance.id"] == m["service.instance.id"] {
		t.Fatal("未固定时每次应生成不同的实例标识")
	}
}

// stackErr 让 %+v 展开多行，模拟 pkg/errors 风格的带栈错误。
type stackErr struct{}

func (stackErr) Error() string { return "boom" }
func (stackErr) Format(s fmt.State, verb rune) {
	_, _ = fmt.Fprint(s, "boom\n  at demo.go:12")
}

// TestErrorFieldsKeepsStack 三件套的第三件：能取到栈时必须写进
// exception.stacktrace，而不是让它留在 body 里。
func TestErrorFieldsKeepsStack(t *testing.T) {
	m := map[string]string{}
	for _, f := range ErrorFields(stackErr{}) {
		m[f.Key] = f.String
	}
	if !strings.Contains(m["exception.stacktrace"], "demo.go:12") {
		t.Fatalf("应保留栈信息，实际 %q", m["exception.stacktrace"])
	}
}

// TestSeverityCoreSkipsDisabledLevel 低于启用级别时不应写出任何内容。
func TestSeverityCoreSkipsDisabledLevel(t *testing.T) {
	var buf bytes.Buffer
	core := severityNumberCore{zapcore.NewCore(
		zapcore.NewJSONEncoder(encoderConfig(false)), zapcore.AddSync(&buf), zapcore.ErrorLevel)}
	zap.New(core).Info("ignored")
	if buf.Len() != 0 {
		t.Fatalf("低于阈值的日志不应输出，实际 %s", buf.String())
	}
}

// TestNewWithoutFileDir 容器部署的推荐形态：不落盘，只写 stdout。
// 覆盖「文件与 console 都未启用时兜底到 stdout」这条分支，避免配置成
// dir 为空、console 为 false 时得到一个什么都不输出的日志器。
func TestNewWithoutFileDir(t *testing.T) {
	cfg := config.Log{Dir: "", Format: "json", Level: "info", Console: false}
	l, err := New(Options{Config: cfg, Service: "tenon"})
	if err != nil {
		t.Fatalf("dir 为空时应回落 stdout 而不是报错: %v", err)
	}
	if l == nil {
		t.Fatal("应返回可用的日志器")
	}
	_ = l.Sync()
}

// TestResourceFieldsTopology 机房标签只在配置了才输出：单机房部署写空值
// 会让索引里多出无意义的字段，按 region 聚合时还会混进一个空串桶。
func TestResourceFieldsTopology(t *testing.T) {
	withTopo := map[string]string{}
	for _, f := range resourceFields(Options{Service: "tenon", Region: "sh", Zone: "sh-a"}) {
		withTopo[f.Key] = f.String
	}
	if withTopo["cloud.region"] != "sh" || withTopo["cloud.availability_zone"] != "sh-a" {
		t.Fatalf("应输出拓扑字段，实际 %v", withTopo)
	}

	plain := map[string]struct{}{}
	for _, f := range resourceFields(Options{Service: "tenon"}) {
		plain[f.Key] = struct{}{}
	}
	if _, ok := plain["cloud.region"]; ok {
		t.Fatal("未配置机房时不应输出 cloud.region")
	}
	if _, ok := plain["cloud.availability_zone"]; ok {
		t.Fatal("未配置可用区时不应输出 cloud.availability_zone")
	}
}

// TestEncodedTimeIsRFC3339 时间格式必须是 RFC3339。
//
// 采集端的时间解析默认就是 RFC3339：Loki 的 timestamp stage、Filebeat 的
// date 处理器都按它来。zap 的 ISO8601TimeEncoder 把偏移写成 `+0800`，
// 不符合 RFC3339，会强迫每套部署加一条自定义时间格式——这正是要避免的
// 「接入时需要适配」。
func TestEncodedTimeIsRFC3339(t *testing.T) {
	var buf bytes.Buffer
	l := zap.New(zapcore.NewCore(
		zapcore.NewJSONEncoder(encoderConfig(false)), zapcore.AddSync(&buf), zapcore.DebugLevel))
	l.Info("x")

	var rec map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
		t.Fatalf("日志不是合法 JSON: %v，%s", err, buf.String())
	}
	ts, _ := rec["time"].(string)
	if _, err := time.Parse(time.RFC3339Nano, ts); err != nil {
		t.Fatalf("time 必须能被 RFC3339 解析，实际 %q: %v", ts, err)
	}
	if strings.Contains(ts, "+0800") || strings.Contains(ts, "-0700") {
		t.Fatalf("不应输出 ISO8601 的紧凑偏移，实际 %q", ts)
	}
}

// TestStdoutEncoderStaysJSONWhenNotTTY stdout 一旦输出彩色文本，
// filelog / ndjson 解析全部失效。这里钉住「非终端一律 JSON」。
func TestStdoutEncoderStaysJSONWhenNotTTY(t *testing.T) {
	if isTerminal(os.Stdout) {
		t.Skip("当前 stdout 是终端，彩色输出是预期行为")
	}
	enc := stdoutEncoder(config.Log{Format: "console"})
	buf, err := enc.EncodeEntry(zapcore.Entry{
		Level: zapcore.InfoLevel, Time: time.Now(), Message: "x",
	}, nil)
	if err != nil {
		t.Fatalf("编码失败: %v", err)
	}
	out := buf.String()
	var rec map[string]any
	if err := json.Unmarshal([]byte(out), &rec); err != nil {
		t.Fatalf("非终端应输出 JSON，实际 %q", out)
	}
	if rec["body"] != "x" {
		t.Fatalf("JSON 应带 body 字段，实际 %s", out)
	}
}

// TestResourceFieldsIncludesHostName host.name 是语义约定的 Stable 属性，
// 多副本排查靠它定位机器；采集端不会替应用补这个字段。
func TestResourceFieldsIncludesHostName(t *testing.T) {
	want, err := os.Hostname()
	if err != nil || strings.TrimSpace(want) == "" {
		t.Skip("当前环境取不到主机名")
	}
	m := map[string]string{}
	for _, f := range resourceFields(Options{Service: "tenon"}) {
		m[f.Key] = f.String
	}
	if m["host.name"] != want {
		t.Fatalf("host.name 应为 %q，实际 %q", want, m["host.name"])
	}
}

// TestEmitFatalIsJSON 极早期启动失败也要输出可解析的一行。
//
// 容器里 stderr 与 stdout 共用同一个日志驱动，都会进采集流；裸文本会让解析器
// 在进程退出前遇到一行不可解析的内容。字段刻意少：Resource 还没确定。
func TestEmitFatalIsJSON(t *testing.T) {
	var buf bytes.Buffer
	emitFatalTo(&buf, "启动失败", errors.New("dial tcp 127.0.0.1:3306: connect refused"))

	line := strings.TrimSpace(buf.String())
	var rec map[string]any
	if err := json.Unmarshal([]byte(line), &rec); err != nil {
		t.Fatalf("输出必须是单行 JSON，实际 %q: %v", line, err)
	}
	if rec["severity_text"] != "ERROR" || rec["severity_number"] != float64(17) {
		t.Fatalf("severity 字段不符: %v", rec)
	}
	if rec["body"] != "启动失败" {
		t.Fatalf("body 不符: %v", rec["body"])
	}
	if _, err := time.Parse(time.RFC3339Nano, rec["time"].(string)); err != nil {
		t.Fatalf("time 必须是 RFC3339: %v", err)
	}
	if msg, _ := rec["exception.message"].(string); !strings.Contains(msg, "connect refused") {
		t.Fatalf("异常信息应保留: %v", rec["exception.message"])
	}
}
