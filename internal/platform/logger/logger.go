// Package logger 基于 Zap 提供结构化日志：JSON 落盘 + 控制台彩色输出 + 按大小/日期轮转 +
// 采样限流，并提供 GORM 慢查询日志适配器。
package logger

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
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

// Level 返回当前日志级别名。
func Level() string { return level.Level().String() }

// New 创建日志器。文件输出为 JSON（便于采集），控制台按 format 决定是否彩色。
func New(o Options) (*zap.Logger, error) {
	// 复用全局 AtomicLevel：管理端热改级别后，重建 logger 也不会丢设置。
	lvl := level
	lvl.SetLevel(parseLevel(o.Config.Level))

	consoleEnc := newEncoder(o.Config.Format == "console")
	fileEnc := newEncoder(false)

	var cores []zapcore.Core
	consoleEnabled := o.Config.Console
	if consoleEnabled {
		cores = append(cores, zapcore.NewCore(consoleEnc, zapcore.Lock(os.Stdout), lvl))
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
		cores = append(cores, zapcore.NewCore(fileEnc, zapcore.AddSync(w), lvl))
	}
	if len(cores) == 0 {
		cores = append(cores, zapcore.NewCore(consoleEnc, zapcore.Lock(os.Stdout), lvl))
	}

	core := zapcore.NewTee(cores...)
	// severity_number 必须在采样之前补：采样后丢弃的记录本就不写出，
	// 放后面只会让保留下来的那条少一个字段。
	core = severityNumberCore{core}
	// 采样：每秒前 100 条全量，之后同类日志每 100 条保留 1 条，防止突发流量打爆磁盘
	core = zapcore.NewSamplerWithOptions(core, time.Second, 100, 100)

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

// ErrorFields 按语义约定把 error 拆成 error.type / error.message / error.stack_trace。
//
// 为什么不用 zap.Error：它只写一个字符串字段 error，类型与栈都混在正文里，
// 无法按异常类型聚合。error.type 必须低基数（Go 里用类型名，Java 里用异常类名）。
func ErrorFields(err error) []zap.Field {
	if err == nil {
		return nil
	}
	fields := []zap.Field{
		zap.String("error.type", fmt.Sprintf("%T", err)),
		zap.String("error.message", err.Error()),
	}
	// pkg/errors 风格的 %+v 会展开调用栈；标准库 error 只有单行。
	// 取不到就留空，不伪造一个「当前位置」的栈冒充异常现场。
	if detail := fmt.Sprintf("%+v", err); strings.Contains(detail, "\n") {
		fields = append(fields, zap.String("error.stack_trace", detail))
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
		TimeKey:        "time",
		LevelKey:       "severity_text",
		NameKey:        "logger",
		CallerKey:      "caller",
		FunctionKey:    zapcore.OmitKey,
		MessageKey:     "body",
		StacktraceKey:  "stack",
		LineEnding:     zapcore.DefaultLineEnding,
		EncodeLevel:    zapcore.CapitalLevelEncoder,
		EncodeTime:     zapcore.ISO8601TimeEncoder,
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
	return &gormLogger{zap: z.Named("gorm"), level: level, slow: slow}
}

type gormLogger struct {
	zap   *zap.Logger
	level gormlogger.LogLevel
	slow  time.Duration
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
		zap.Duration("elapsed", elapsed),
		zap.Int64("rows", rows),
		zap.String("sql", sql),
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

// StackField 返回当前调用栈字符串，供 panic 日志使用。
func StackField() zap.Field {
	buf := make([]byte, 8<<10)
	n := runtime.Stack(buf, false)
	return zap.String("stack", string(buf[:n]))
}

// Fields 是日志字段的简写集合。
type Fields = []zap.Field

// F 构造单个字段。
func F(key string, val any) zap.Field {
	switch v := val.(type) {
	case string:
		return zap.String(key, v)
	case int:
		return zap.Int(key, v)
	case int64:
		return zap.Int64(key, v)
	case float64:
		return zap.Float64(key, v)
	case bool:
		return zap.Bool(key, v)
	case time.Duration:
		return zap.Duration(key, v)
	case error:
		return zap.Error(v)
	default:
		return zap.Any(key, val)
	}
}

// Str 构造字符串字段。
func Str(key, val string) zap.Field { return zap.String(key, val) }

// Int 构造整型字段。
func Int(key string, val int) zap.Field { return zap.Int(key, val) }

// Err 构造错误字段。
func Err(err error) zap.Field { return zap.Error(err) }
