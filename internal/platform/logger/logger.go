// Package logger 基于 Zap 提供结构化日志：JSON 落盘 + 控制台彩色输出 + 按大小/日期轮转 +
// 采样限流，并提供 GORM 慢查询日志适配器。
package logger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"gopkg.in/natefinch/lumberjack.v2"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/pkg/telemetry"
)

// Options 日志构建参数。
type Options struct {
	Config  config.Log
	Service string
	Env     string
	Version string
	// Instance 是 service.instance.id。为空时由 New 生成 UUID v4——
	// OTel 要求 service.namespace + service.name + instance.id 三元组全局唯一。
	Instance string
	// Region / Zone 是部署拓扑，输出为 cloud.region / cloud.availability_zone。
	// 这两个属性在语义约定里仍是 Development，但是目前唯一的标准名；
	// 私有部署（非公有云）也照用，语义就是「机房 / 可用区」。
	Region string
	Zone   string
}

// defaultLogger 保存最近一次 New 创建的 logger。
// 业务代码通常不持有 logger 引用，From 需要一个可用的默认实例。
var defaultLogger atomic.Pointer[zap.Logger]

// level 保存当前日志级别，供管理端运行期调整。
//
// zap 的 AtomicLevel 会同步更新所有引用它的 core，因此不需要重建 logger。
var level = zap.NewAtomicLevelAt(zapcore.InfoLevel)

// SetLevel 运行期调整日志级别，返回 false 表示级别名非法。
func SetLevel(s string) bool {
	l, err := zapcore.ParseLevel(s)
	if err != nil {
		return false
	}
	level.SetLevel(l)
	return true
}

// New 创建日志器。
//
// 出口固定两路：stdout（供容器运行时与采集端）与文件（裸机 tail）。
// 两路的编码规则不同：
//   - 文件**永远是 JSON**，`format` 不影响它；
//   - stdout 只有在 `format: console` 且确实连着终端时才输出彩色文本，
//     其余情况一律 JSON。
//
// 这条约束是为了「接入采集端不需要额外适配」：容器里的 stdout 是管道，
// 一旦输出彩色文本，filelog / ndjson 解析全部失效，而运维只是改了一个
// 看起来无害的 format 开关。
func New(o Options) (*zap.Logger, error) {
	// 复用全局 AtomicLevel：管理端热改级别后，重建 logger 也不会丢设置。
	lvl := level
	lvl.SetLevel(parseLevel(o.Config.Level))

	// 彩色只给「人在终端前面看」这一种场景。
	stdoutEnc := stdoutEncoder(o.Config)
	fileEnc := newEncoder(false)

	var cores []zapcore.Core
	if o.Config.Console {
		cores = append(cores, outputCore(stdoutEnc, zapcore.Lock(os.Stdout), lvl, o.Config.Redact))
	}
	if o.Config.Dir != "" {
		if err := os.MkdirAll(o.Config.Dir, 0o755); err != nil {
			return nil, err
		}
		name := o.Config.Filename
		if name == "" {
			name = "tenon.log"
		}
		w := &lumberjack.Logger{
			Filename:   filepath.Join(o.Config.Dir, name),
			MaxSize:    orDefault(o.Config.MaxSizeMB, 64),
			MaxAge:     orDefault(o.Config.MaxAgeDays, 14),
			MaxBackups: orDefault(o.Config.MaxBackups, 30),
			Compress:   o.Config.Compress,
			LocalTime:  true,
		}
		cores = append(cores, outputCore(fileEnc, zapcore.AddSync(w), lvl, o.Config.Redact))
	}
	if len(cores) == 0 {
		cores = append(cores, outputCore(stdoutEnc, zapcore.Lock(os.Stdout), lvl, o.Config.Redact))
	}

	core := zapcore.NewTee(cores...)
	// severity_number 必须在采样之前补：采样后丢弃的记录本就不写出，
	// 放后面只会让保留下来的那条少一个字段。
	core = severityNumberCore{core}
	// 采样只作用于 Warn 及以下；Error 及以上全量保留——异常风暴时被丢掉的
	// 恰恰是最该留下的那几条，这是采样器最常见的误用。
	if c := newLevelSampler(core, o.Config.SamplingInitial, o.Config.SamplingThereafter, zapcore.ErrorLevel); c != nil {
		core = c
	}

	opts := []zap.Option{
		zap.AddCaller(),
		zap.AddCallerSkip(0),
		zap.Fields(resourceFields(o)...),
	}
	if !o.Config.Caller {
		opts = []zap.Option{zap.Fields(resourceFields(o)...), zap.AddCallerSkip(0)}
	}
	l := zap.New(core, opts...)
	defaultLogger.Store(l)
	return l, nil
}

// isTerminal 判断输出目标是不是终端。
//
// 用 ModeCharDevice 而不是引入 x/term：两者在此处的差别只有 /dev/null
// 会被误判为终端，代价是往 /dev/null 写彩色码，没有实际影响。
func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

// stdoutEncoder 决定 stdout 用什么编码。
//
// 只有「配置成 console 且确实连着终端」才输出彩色文本；其余情况一律 JSON。
// 容器里的 stdout 是管道，一旦因为改了 format 就输出彩色文本，
// filelog / ndjson 解析会全部失效，而运维只是动了一个看起来无害的开关。
func stdoutEncoder(cfg config.Log) zapcore.Encoder {
	return newEncoder(cfg.Format == "console" && isTerminal(os.Stdout))
}

// outputCore 构造单个出口的 core，按需在最内层套脱敏。
//
// 脱敏包在出口上而不是整条链的最外层：外层包装的 Check 会把写入目标改成自己，
// 从而绕过中间的采样器（采样在 Check 阶段计数），表现为「配了采样却一条没少」。
// 出口是叶子节点，在这里替换字段既覆盖所有写入路径，也不影响上游的判定逻辑。
func outputCore(enc zapcore.Encoder, ws zapcore.WriteSyncer, lvl zapcore.LevelEnabler, redact bool) zapcore.Core {
	c := zapcore.NewCore(enc, ws, lvl)
	if redact {
		return redactCore{c}
	}
	return c
}

// resourceFields 生成 OTel Resource 属性。
//
// 字段名严格用语义约定：service.name（Stable, Required）、service.version、
// service.instance.id、deployment.environment.name。不用平铺的 service/env，
// 否则每个采集端都要写一份映射表，标准就白对了。
func resourceFields(o Options) []zap.Field {
	service := strings.TrimSpace(o.Service)
	if service == "" {
		// 语义约定规定：未指定时 MUST 退化为 unknown_service:<进程名>。
		if exe, err := os.Executable(); err == nil {
			service = "unknown_service:" + filepath.Base(exe)
		} else {
			service = "unknown_service"
		}
	}
	instance := strings.TrimSpace(o.Instance)
	if instance == "" {
		// 推荐 UUID v4：每次启动一个新值，同一服务多副本因此可区分。
		instance = uuid.NewString()
	}
	fields := []zap.Field{
		zap.String("service.name", service),
		zap.String("service.version", o.Version),
		zap.String("service.instance.id", instance),
		zap.String("deployment.environment.name", deploymentEnvironment(o.Env)),
	}
	// host.name 是语义约定的 Stable 属性，多副本排查靠它定位到机器。
	// 取不到就不写，不编造一个空值占位。
	if h, err := os.Hostname(); err == nil && strings.TrimSpace(h) != "" {
		fields = append(fields, zap.String("host.name", h))
	}
	// 拓扑字段按需输出：单机房部署留空，不写空值污染索引。
	if v := strings.TrimSpace(o.Region); v != "" {
		fields = append(fields, zap.String("cloud.region", v))
	}
	if v := strings.TrimSpace(o.Zone); v != "" {
		fields = append(fields, zap.String("cloud.availability_zone", v))
	}
	return fields
}

// deploymentEnvironment 把本项目的环境名映射到语义约定的 well-known 值。
// 规范要求：存在匹配的 well-known 值时 MUST 使用它，不能自造 "prod"。
func deploymentEnvironment(env string) string {
	switch strings.ToLower(strings.TrimSpace(env)) {
	case "prod", "production":
		return "production"
	case "dev", "development":
		return "development"
	case "test":
		return "test"
	case "staging", "stage":
		return "staging"
	default:
		return env
	}
}

// severityNumbers 是 Zap 级别到 OTel SeverityNumber 的映射。
// Logs Data Model 明确以 Zap 举例：单一严重度取所在区间的最小值——
// DEBUG 5、INFO 9、WARN 13、ERROR 17、FATAL 21。
var severityNumbers = map[zapcore.Level]int{
	zapcore.DebugLevel:  5,
	zapcore.InfoLevel:   9,
	zapcore.WarnLevel:   13,
	zapcore.ErrorLevel:  17,
	zapcore.DPanicLevel: 17,
	zapcore.PanicLevel:  21,
	zapcore.FatalLevel:  21,
}

// severityNumberCore 在写出前补 severity_number。
// zap 的 EncodeLevel 只能写一个键，而 Data Model 要求 SeverityText 与
// SeverityNumber 成对出现（只给字符串时，告警规则要自己维护一份映射表）。
type severityNumberCore struct{ zapcore.Core }

func (c severityNumberCore) With(fields []zapcore.Field) zapcore.Core {
	return severityNumberCore{c.Core.With(fields)}
}

func (c severityNumberCore) Check(e zapcore.Entry, ce *zapcore.CheckedEntry) *zapcore.CheckedEntry {
	if c.Enabled(e.Level) {
		return ce.AddCore(e, c)
	}
	return ce
}

func (c severityNumberCore) Write(e zapcore.Entry, fields []zapcore.Field) error {
	n, ok := severityNumbers[e.Level]
	if !ok {
		n = 9
	}
	return c.Core.Write(e, append(fields, zap.Int("severity_number", n)))
}

// EmitFatal 在日志器尚未就绪（极早期启动失败）时向 stderr 输出一行
// 与正式日志同结构的最小 JSON。
//
// 容器里 stderr 与 stdout 走同一个日志驱动，都会进采集流；一行裸文本会让
// 解析器在进程退出前碰到不可解析的记录。这里的字段刻意少：Resource 还没
// 确定，编造 service.name / instance.id 只会污染索引。
func EmitFatal(body string, err error) { emitFatalTo(os.Stderr, body, err) }

func emitFatalTo(w io.Writer, body string, err error) {
	rec := struct {
		Time           string `json:"time"`
		SeverityText   string `json:"severity_text"`
		SeverityNumber int    `json:"severity_number"`
		Body           string `json:"body"`
		ExceptionMsg   string `json:"exception.message,omitempty"`
	}{
		Time:           time.Now().Format(time.RFC3339Nano),
		SeverityText:   "ERROR",
		SeverityNumber: 17,
		Body:           body,
	}
	if err != nil {
		rec.ExceptionMsg = err.Error()
	}
	b, mErr := json.Marshal(rec)
	if mErr != nil {
		// 序列化失败不该盖住原始错误；退回最小可读输出。
		fmt.Fprintf(w, "%s: %v\n", body, err)
		return
	}
	fmt.Fprintln(w, string(b))
}

// ErrorFields 按语义约定把 error 拆成 exception.type / exception.message / exception.stacktrace。
//
// 为什么不用 zap.Error：它只写一个字符串字段 error，类型与栈都混在正文里，
// 无法按异常类型聚合。exception.type 必须低基数（Go 里用类型名，Java 里用异常类名）。
//
// 字段名用 exception.* 而不是 error.*：语义约定里 error.type 属于 HTTP/RPC 的
// 错误分类，异常本身是 exception 命名空间；两者混用会让采集端的异常聚合规则落空。
func ErrorFields(err error) []zap.Field {
	if err == nil {
		return nil
	}
	fields := []zap.Field{
		zap.String("exception.type", fmt.Sprintf("%T", err)),
		zap.String("exception.message", err.Error()),
	}
	// pkg/errors 风格的 %+v 会展开调用栈；标准库 error 只有单行。
	// 取不到就留空，不伪造一个「当前位置」的栈冒充异常现场。
	if detail := fmt.Sprintf("%+v", err); strings.Contains(detail, "\n") {
		fields = append(fields, zap.String("exception.stacktrace", detail))
	}
	return fields
}

// From 返回携带链路号的日志器。
//
// 为什么不再让业务自己拼 trace_id：日志里的链路字段一旦漏写一处，那条日志
// 在采集端就断了，而这种漏写在 code review 里几乎看不出来。统一走 From(ctx)，
// 字段名与访问日志、审计日志统一为 trace_id，采集端按同一个键关联即可。
//
// ctx 里没有链路号（后台任务、启动阶段）时返回默认 logger，不写空字段。
func From(ctx context.Context) *zap.Logger {
	base := defaultLogger.Load()
	if base == nil {
		// 还没初始化就有人打日志（极早期启动路径）：丢弃而不是 panic。
		base = zap.NewNop()
	}
	fields := make([]zap.Field, 0, 3)
	if id := telemetry.TraceID(ctx); id != "" {
		fields = append(fields, zap.String("trace_id", id))
	}
	if span := telemetry.SpanID(ctx); span != "" {
		fields = append(fields, zap.String("span_id", span))
	}
	if flags := telemetry.TraceFlags(ctx); flags != "" {
		fields = append(fields, zap.String("trace_flags", flags))
	}
	if len(fields) == 0 {
		return base
	}
	return base.With(fields...)
}

func orDefault(v, def int) int {
	if v <= 0 {
		return def
	}
	return v
}

func parseLevel(s string) zapcore.Level {
	l, err := zapcore.ParseLevel(s)
	if err != nil {
		return zapcore.InfoLevel
	}
	return l
}

// encoderConfig 是 JSON 与控制台共用的字段配置，抽出来是为了让测试
// 与生产用同一份键名——否则测试里另写一套，改了字段名测试照样绿。
func encoderConfig(console bool) zapcore.EncoderConfig {
	encCfg := zapcore.EncoderConfig{
		TimeKey:       "time",
		LevelKey:      "severity_text",
		NameKey:       "logger",
		CallerKey:     "caller",
		FunctionKey:   zapcore.OmitKey,
		MessageKey:    "body",
		StacktraceKey: "exception.stacktrace",
		LineEnding:    zapcore.DefaultLineEnding,
		EncodeLevel:   zapcore.CapitalLevelEncoder,
		// RFC3339 而不是 ISO8601：后者的时区偏移写作 `+0800`，不规范，Loki 的
		// timestamp stage、Filebeat 的 date 处理器默认都按 RFC3339 解析，
		// 用 ISO8601 会强迫每个采集端加一条自定义时间格式。
		EncodeTime:     zapcore.RFC3339NanoTimeEncoder,
		EncodeDuration: zapcore.MillisDurationEncoder,
		EncodeCaller:   zapcore.ShortCallerEncoder,
	}
	if console {
		encCfg.EncodeLevel = zapcore.CapitalColorLevelEncoder
		encCfg.EncodeTime = func(t time.Time, enc zapcore.PrimitiveArrayEncoder) {
			enc.AppendString(t.Format("15:04:05.000"))
		}
	}
	return encCfg
}

func newEncoder(console bool) zapcore.Encoder {
	encCfg := encoderConfig(console)
	if console {
		return zapcore.NewConsoleEncoder(encCfg)
	}
	return zapcore.NewJSONEncoder(encCfg)
}

// Gorm 返回适配 Zap 的 GORM 日志器，支持慢 SQL 告警与错误记录。
func Gorm(z *zap.Logger, db config.DB) gormlogger.Interface {
	level := gormlogger.Warn
	switch db.LogLevel {
	case "silent":
		level = gormlogger.Silent
	case "error":
		level = gormlogger.Error
	case "info":
		level = gormlogger.Info
	}
	slow := db.SlowThreshold
	if slow <= 0 {
		slow = 200 * time.Millisecond
	}
	// 双引号在 mysql/sqlite 下包值、在 postgres 下包标识符。归一化必须先知道
	// 这一点，否则要么漏值，要么把 PG 的表名抹成 `?`。方言判断在配置层完成，
	// 这里只接一个布尔。
	return &gormLogger{zap: z.Named("gorm"), quoteIsValue: db.QuoteIsValue(), level: level, slow: slow}
}

type gormLogger struct {
	zap *zap.Logger
	// quoteIsValue 表示 SQL 文本里的双引号是值还是标识符，由方言决定。
	quoteIsValue bool
	level        gormlogger.LogLevel
	slow         time.Duration
}

func (g *gormLogger) LogMode(level gormlogger.LogLevel) gormlogger.Interface {
	n := *g
	n.level = level
	return &n
}

func (g *gormLogger) Info(_ context.Context, msg string, args ...any) {
	if g.level >= gormlogger.Info {
		g.zap.Sugar().Infof(msg, args...)
	}
}

func (g *gormLogger) Warn(_ context.Context, msg string, args ...any) {
	if g.level >= gormlogger.Warn {
		g.zap.Sugar().Warnf(msg, args...)
	}
}

func (g *gormLogger) Error(_ context.Context, msg string, args ...any) {
	if g.level >= gormlogger.Error {
		g.zap.Sugar().Errorf(msg, args...)
	}
}

func (g *gormLogger) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	elapsed := time.Since(begin)
	sql, rows := fc()

	// 指标与日志级别无关：silent 模式下也要知道库调用快不快、有没有失败。
	// error.type 只在真正的故障时填：查无记录属于正常结果，不该记成错误。
	errorType := ""
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		errorType = fmt.Sprintf("%T", err)
	}
	telemetry.ObserveDB(sqlOperation(sql), errorType, elapsed)

	if g.level <= gormlogger.Silent {
		return
	}
	fields := []zap.Field{
		zap.String("trace_id", telemetry.TraceID(ctx)),
		zap.String("db.operation.name", sqlOperation(sql)),
		zap.Float64("db.client.operation.duration", elapsed.Seconds()),
		zap.Int64("db.response.returned_rows", rows),
		zap.String("db.query.text", normalizeQuery(sql, g.quoteIsValue)),
	}
	switch {
	case err != nil && !errors.Is(err, gorm.ErrRecordNotFound) && g.level >= gormlogger.Error:
		g.zap.Error("SQL 执行失败", append(fields, zap.Error(err))...)
	case elapsed > g.slow && g.level >= gormlogger.Warn:
		g.zap.Warn("慢 SQL", fields...)
	case g.level >= gormlogger.Info:
		g.zap.Debug("SQL", fields...)
	}
}

// sqlOperation 只取语句动词做标签。完整 SQL 放进标签会打爆 Prometheus 基数。
func sqlOperation(sql string) string {
	s := strings.TrimSpace(strings.ToLower(sql))
	for _, op := range []string{"select", "insert", "update", "delete"} {
		if strings.HasPrefix(s, op) {
			return op
		}
	}
	return "other"
}

// Fields 是日志字段的简写集合。
type Fields = []zap.Field
