// Package telemetry 集中存放链路标识与 Prometheus 指标。
//
// 指标名固定在这里，避免中间件、数据库日志、HTTP 客户端各写一份字符串；
// Snapshot 只读默认注册表，供管理端展示本进程的累计概览，不引入外部存储。
package telemetry

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	dto "github.com/prometheus/client_model/go"
)

// 指标名。
//
// HTTP / DB / 出站三类直接采用 OpenTelemetry 语义约定里的指标名，按
// prometheus 兼容规范把点换成下划线、单位 s 换成 _seconds 后缀：
//   - http.server.request.duration      → http_server_request_duration_seconds（Stable）
//   - http.client.request.duration      → http_client_request_duration_seconds（Stable）
//   - db.client.operation.duration      → db_client_operation_duration_seconds（Stable）
//   - http.server.active_requests       → http_server_active_requests（Development）
//
// 刻意不另建 *requests_total 计数器：语义约定里没有"请求总数"这个指标，
// 数量由直方图的 _count 派生。多维护一个 counter 等于给自己留一份可能对不上的
// 第二事实源。
//
// tenon_ 前缀只留给没有标准对应的自定义域（业务操作、构建信息）。
const (
	HTTPServerRequestDuration = "http_server_request_duration_seconds"
	HTTPServerActiveRequests  = "http_server_active_requests"
	HTTPClientRequestDuration = "http_client_request_duration_seconds"
	DBClientOperationDuration = "db_client_operation_duration_seconds"
	BusinessOperations        = "tenon_business_operations_total"
	BuildInfo                 = "tenon_build_info"
	// 前端埋点：浏览器侧没有标准指标名，按自定义域命名，但同样遵守
	// 「单位入名」「低基数标签」两条规矩。
	FrontendEvents      = "tenon_frontend_events_total"
	FrontendErrors      = "tenon_frontend_errors_total"
	FrontendWebVitalMs  = "tenon_frontend_web_vital_milliseconds"
	FrontendLayoutShift = "tenon_frontend_cumulative_layout_shift"
	// RateLimitDenied 按桶记录被拒次数：scope 区分 ip / device / user / auth。
	// 没有它，「限流生效了没有、哪个桶在拒」只能靠猜；有了它才能告警与调额度。
	RateLimitDenied = "tenon_rate_limit_denied_total"
	// AuthLockout 是按「账号 + 来源」组合锁定的次数。scope 只有 account_source
	// 一种取值（预留扩展）。按 username 打标签会让攻击者用随机用户名把基数打爆，
	// 所以这里只按维度计数；具体是哪个账号被锁，看登录日志。
	AuthLockout = "tenon_auth_lockout_total"
	// AuditDropped 记录审计异步队列满载丢弃条数。
	AuditDropped = "tenon_audit_dropped_total"
)

type contextKey struct{}

// trace 是一次请求的链路上下文，字段名与取值直接对应 OTel Logs Data Model
// 的 TraceId / SpanId / TraceFlags（后者是 W3C Trace Context 的字节标志）。
//
// 三个值一起存而不是分开三个 key：SpanId 存在时 TraceId 必须存在（Data Model
// 的约束），分开存很容易出现「只有 span 没有 trace」的非法组合。
type trace struct {
	id    string
	span  string
	flags string // 两位小写十六进制，如 "01"（SAMPLED）
}

// WithSpan 写入完整的链路上下文。
// flags 为空时按 "01"（已采样）处理：本进程不做头部采样，产出即代表可观测。
func WithSpan(ctx context.Context, traceID, spanID, flags string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if traceID == "" {
		return ctx
	}
	if flags == "" {
		flags = "01"
	}
	return context.WithValue(ctx, contextKey{}, trace{id: traceID, span: spanID, flags: flags})
}

// WithTraceID 只写链路号，保留给「拿不到 span」的场景（后台任务、旧调用方）。
func WithTraceID(ctx context.Context, id string) context.Context {
	return WithSpan(ctx, id, "", "")
}

// TraceID 读取 context 中的链路标识。
func TraceID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if v, ok := ctx.Value(contextKey{}).(trace); ok {
		return v.id
	}
	return ""
}

// SpanID 读取当前请求的 span 标识（16 位小写十六进制）。
func SpanID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if v, ok := ctx.Value(contextKey{}).(trace); ok {
		return v.span
	}
	return ""
}

// TraceFlags 读取 W3C trace-flags（两位小写十六进制）。
func TraceFlags(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if v, ok := ctx.Value(contextKey{}).(trace); ok {
		return v.flags
	}
	return ""
}

// InjectTrace 把链路标识写进出站请求头。
//
// 两个头都发，各有用途：
//   - X-Trace-Id 是自家约定，内部服务与旧网关按它串联，不要求 32 位十六进制；
//   - traceparent 是 W3C Trace Context，跨系统唯一被 APM / Collector 识别的那一个。
//     只有标准 32 位十六进制才发：把任意字符串塞进去会让下游判定无效并重启追踪，
//     比不发更糟——链路在对方那里断掉且没有任何提示。
//
// parent-id 用当前请求的 span：W3C 里这个字段表示「发起这次调用的 span」，
// 不是「下游的 span」。没有当前 span（后台任务直接调用）时才生成一个，
// 保证头格式合法。
//
// 抽在这里而不是留在某个客户端里：出站调用不止一条路（内部服务、第三方 SDK、
// 脚本），注入规则只该有一份。第二个实现出现时，两边的 parent-id 语义迟早会走偏。
func InjectTrace(ctx context.Context, h http.Header) {
	if ctx == nil || h == nil {
		return
	}
	tid := TraceID(ctx)
	if tid == "" {
		return
	}
	h.Set("X-Trace-Id", tid)
	if !IsTraceID(tid) {
		return
	}
	parent := SpanID(ctx)
	if parent == "" {
		parent = NewSpanID()
	}
	flags := TraceFlags(ctx)
	if flags == "" {
		flags = "01"
	}
	h.Set("traceparent", "00-"+tid+"-"+parent+"-"+flags)
}

// NewTraceID 生成符合 W3C Trace Context 的 trace-id：32 位小写十六进制。
// 用 UUID 去掉连字符即可，随机源与 uuid 一致，且保证非全零。
func NewTraceID() string {
	return strings.ReplaceAll(uuid.NewString(), "-", "")
}

// NewSpanID 生成符合 W3C Trace Context 的 span-id：16 位小写十六进制。
func NewSpanID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		// 随机源不可用时退回时间戳：格式仍合法（下游不会判定无效），
		// 只是唯一性弱一些——比发出非法头或干脆不带头好。
		return fmt.Sprintf("%016x", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

// IsTraceID 判断是否为合法的 W3C trace-id（32 位小写十六进制、非全零）。
func IsTraceID(s string) bool {
	if len(s) != 32 {
		return false
	}
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'f':
		default:
			return false
		}
	}
	return strings.Trim(s, "0") != ""
}

// 桶边界直接取语义约定推荐的 ExplicitBucketBoundaries，不自定一套：
// 分位数在不同系统之间要能对比，前提是桶一致。
var (
	httpBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.075, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 7.5, 10}
	dbBuckets   = []float64{0.001, 0.005, 0.01, 0.05, 0.1, 0.5, 1, 5, 10}
)

// dbSystem 是本进程使用的 DBMS 类型，对应语义约定 db.system.name（Required）。
// migration 阶段还没建库，缺省 other_sql 是规范给出的兜底值。
var dbSystem atomic.Value

var (
	// 标签名是语义约定属性名按下划线转换的结果，不另起中英文缩写。
	httpServerDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    HTTPServerRequestDuration,
		Help:    "入站 HTTP 请求耗时（秒），语义约定 http.server.request.duration。",
		Buckets: httpBuckets,
	}, []string{"http_request_method", "http_route", "http_response_status_code"})

	// active_requests 在语义约定里是 UpDownCounter；Prometheus 侧导出为 gauge。
	httpActive = promauto.NewGauge(prometheus.GaugeOpts{
		Name: HTTPServerActiveRequests,
		Help: "当前处理中的请求数，语义约定 http.server.active_requests。",
	})

	buildInfo = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: BuildInfo,
		Help: "构建与部署标识，样本值恒为 1。",
	}, []string{"version", "env", "region", "zone", "instance"})

	rateLimitDenied = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: RateLimitDenied,
		Help: "限流拒绝次数（按桶）。device 桶持续增长通常意味着指纹碰撞或单设备滥用。",
	}, []string{"scope"})

	authLockout = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: AuthLockout,
		Help: "登录锁定次数（按维度）。持续增长说明该账号/该出口正在被爆破，需查登录日志。",
	}, []string{"scope"})

	auditDropped = promauto.NewCounter(prometheus.CounterOpts{
		Name: AuditDropped,
		Help: "审计异步队列满载丢弃的日志条数；非零说明审计落库跟不上写入峰值。",
	})

	businessOps = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: BusinessOperations,
		Help: "业务操作计数（按模块与结果）；无对应语义约定，按自定义域命名。",
	}, []string{"module", "result"})

	// 标签不含 SQL 文本或表名：语句模板千变万化，放进标签会打爆基数。
	dbClientDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    DBClientOperationDuration,
		Help:    "数据库客户端操作耗时（秒），语义约定 db.client.operation.duration。",
		Buckets: dbBuckets,
	}, []string{"db_system_name", "db_operation_name", "error_type"})

	// server_address 用逻辑服务名：语义约定要的是「客户端配置的地址」，
	// 不把完整 URL 或 query 放进标签，避免高基数与敏感信息泄漏。
	httpClientDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    HTTPClientRequestDuration,
		Help:    "出站 HTTP 调用耗时（秒），语义约定 http.client.request.duration。",
		Buckets: httpBuckets,
	}, []string{"http_request_method", "server_address", "http_response_status_code", "error_type"})

	// 前端埋点。page 用路由模板（前端保证），不放完整 URL，避免基数爆炸。
	frontendEvents = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: FrontendEvents,
		Help: "前端上报事件数（按类型与页面）。",
	}, []string{"type", "page"})

	frontendErrors = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: FrontendErrors,
		Help: "前端错误数（按页面与错误种类）。",
	}, []string{"page", "kind"})

	frontendWebVital = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    FrontendWebVitalMs,
		Help:    "前端 Web Vitals 耗时（毫秒）。",
		Buckets: []float64{100, 250, 500, 1000, 2500, 4000, 8000, 15000},
	}, []string{"metric"})

	frontendLayoutShift = promauto.NewGauge(prometheus.GaugeOpts{
		Name: FrontendLayoutShift,
		Help: "前端最近一次 CLS（无单位，小于 0.1 为良好）。",
	})
)

// 说明：Go 与进程级指标不需要手动注册。client_golang 的 DefaultRegisterer
// 在初始化时就挂了 NewGoCollector 与 NewProcessCollector（go_goroutines、
// go_memstats_*、process_cpu_seconds_total、process_resident_memory_bytes…），
// 再注册一次会 panic "duplicate metrics collector registration"。

// SetDBSystem 记录本进程使用的 DBMS 类型（db.system.name）。
// bootstrap 在数据库就绪后调用；缺省按语义约定兜底 other_sql。
func SetDBSystem(name string) {
	if name == "" {
		name = "other_sql"
	}
	dbSystem.Store(name)
}

func currentDBSystem() string {
	if v, ok := dbSystem.Load().(string); ok && v != "" {
		return v
	}
	return "other_sql"
}

// 连接池采集器只注册一次，db 用原子指针更新。
//
// 不能每次启动都 MustRegister：注册表是包级全局的，测试里每个用例各起一个
// 应用实例，第二次注册就会 panic。生产只启动一次看似没问题，但「只有一次」
// 依赖调用方行为，而注册表是进程级状态——这类假设迟早被并发或复用打破。
var (
	poolDB   atomic.Pointer[sql.DB]
	poolOnce sync.Once
)

// DBPoolCollector 把连接池状态导出为语义约定的连接池指标。
//
// 用 Collector 而不是定时采样：每次抓取现读，值永远新鲜，也不需要额外协程。
// 语义约定里这些是 UpDownCounter（Development），Prometheus 侧一律导出 gauge。
type DBPoolCollector struct{}

// RegisterDBPool 绑定（或替换）被采集的连接池。可重复调用。
func RegisterDBPool(db *sql.DB) {
	if db == nil {
		return
	}
	poolDB.Store(db)
	poolOnce.Do(func() { prometheus.MustRegister(DBPoolCollector{}) })
}

var (
	poolCountDesc = prometheus.NewDesc(
		"db_client_connection_count", "当前连接数（按状态）", []string{"state"}, nil)
	poolLimitDesc = prometheus.NewDesc(
		"db_client_connection_limit", "允许的最大打开连接数", nil, nil)
	poolPendingDesc = prometheus.NewDesc(
		"db_client_connection_pending_requests", "等待获取连接的请求数", nil, nil)
)

func (c DBPoolCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- poolCountDesc
	ch <- poolLimitDesc
	ch <- poolPendingDesc
}

func (c DBPoolCollector) Collect(ch chan<- prometheus.Metric) {
	db := poolDB.Load()
	if db == nil {
		return
	}
	st := db.Stats()
	ch <- prometheus.MustNewConstMetric(poolCountDesc, prometheus.GaugeValue, float64(st.Idle), "idle")
	ch <- prometheus.MustNewConstMetric(poolCountDesc, prometheus.GaugeValue, float64(st.InUse), "used")
	ch <- prometheus.MustNewConstMetric(poolLimitDesc, prometheus.GaugeValue, float64(st.MaxOpenConnections))
	ch <- prometheus.MustNewConstMetric(poolPendingDesc, prometheus.GaugeValue, float64(st.WaitCount))
}

// IncInflight / DecInflight 维护在途请求数。
// SetBuildInfo 暴露构建与部署标识；启动时调用一次。
// 拓扑字段留空时写空串标签，保持标签集合稳定（标签基数不变）。
func SetBuildInfo(version, env, region, zone, instance string) {
	buildInfo.WithLabelValues(version, env, region, zone, instance).Set(1)
}

func IncInflight() { httpActive.Inc() }
func DecInflight() { httpActive.Dec() }

// ObserveHTTP 记录一次入站请求。
//
// 只写直方图：语义约定没有独立的请求计数器，数量由 _count 派生。
// route 用注册模板而不是原始路径（调用方保证），避免标签基数爆炸。
func ObserveHTTP(method, route string, status int, d time.Duration) {
	httpServerDuration.WithLabelValues(method, route, strconv.Itoa(status)).Observe(d.Seconds())
}

// ObserveBusiness 记录业务操作结果。语义约定没有对应指标，属自定义域。
func ObserveBusiness(module, result string) {
	businessOps.WithLabelValues(module, result).Inc()
}

// ObserveDB 记录一次数据库操作。
// errorType 为空表示成功；失败时填错误类型（error.type 是条件必需属性）。
func ObserveDB(operation, errorType string, d time.Duration) {
	dbClientDuration.WithLabelValues(currentDBSystem(), operation, errorType).Observe(d.Seconds())
}

// ObserveOutbound 记录一次出站 HTTP 调用。
// status 为 0 表示没有拿到响应（网络错误、超时）；errorType 为空表示成功。
func ObserveOutbound(service, method string, status int, errorType string, d time.Duration) {
	if service == "" {
		service = "direct"
	}
	if method == "" {
		method = "GET"
	}
	httpClientDuration.WithLabelValues(method, service, strconv.Itoa(status), errorType).
		Observe(d.Seconds())
}

// ObserveRateLimited 记录一次限流拒绝。scope 取 ip / device / user / auth。
func ObserveRateLimited(scope string) {
	rateLimitDenied.WithLabelValues(scope).Inc()
}

// ObserveAuthLockout 记录一次登录锁定。scope 取 account_source。
func ObserveAuthLockout(scope string) {
	authLockout.WithLabelValues(scope).Inc()
}

// ObserveAuditDropped 记录一条被丢弃的审计日志。
func ObserveAuditDropped() { auditDropped.Inc() }

// ObserveFrontendEvent 记录一次前端事件（pageview / event）。
func ObserveFrontendEvent(kind, page string) {
	frontendEvents.WithLabelValues(kind, pageOrUnknown(page)).Inc()
}

// ObserveFrontendError 记录一次前端错误；kind 是错误种类（js / promise / vue / resource）。
func ObserveFrontendError(page, kind string) {
	frontendErrors.WithLabelValues(pageOrUnknown(page), kind).Inc()
}

// ObserveWebVital 记录一条 Web Vitals。
// CLS 无单位，单独用 gauge；其余按毫秒进直方图。
func ObserveWebVital(metric string, value float64) {
	if metric == "CLS" {
		frontendLayoutShift.Set(value)
		return
	}
	frontendWebVital.WithLabelValues(metric).Observe(value)
}

// pageOrUnknown 把空页面统一成 unknown，避免标签里出现空串。
func pageOrUnknown(page string) string {
	if page == "" {
		return "unknown"
	}
	return page
}

// Summary 是一组累计指标的可读视图。
//
// 字段名与指标口径对应：Count 是直方图 _count 之和，Successes/Failures 是按
// 成功条件切开的两部分；P95Ms 的单位写在名字里（ms），不预先换算成秒或保留小数。
type Summary struct {
	Count       uint64  `json:"count"`
	Successes   uint64  `json:"successes"`
	Failures    uint64  `json:"failures"`
	SuccessRate float64 `json:"successRate"`
	P95Ms       float64 `json:"p95Ms"`
}

// Overview 是本进程自启动以来的累计概览。多实例聚合请直接抓 /metrics。
//
// ActiveRequests 对应指标 http_server_active_requests，不用 inflight 这类
// 只有内部人才懂的说法。
type Overview struct {
	HTTP           Summary `json:"http"`
	DB             Summary `json:"db"`
	Outbound       Summary `json:"outbound"`
	ActiveRequests int     `json:"activeRequests"`
}

// Snapshot 从默认 Prometheus 注册表读取当前值，不发网络请求。
//
// 数据源与 /metrics 完全一致（同一个 DefaultGatherer）：管理端页面看到的
// 数字，和采集器抓到的一致，不存在两套统计口径。
func Snapshot() Overview {
	mfs, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		return Overview{}
	}
	o := Overview{
		HTTP: summaryFromHistogram(mfs, HTTPServerRequestDuration, func(m *dto.Metric) bool {
			code, err := strconv.Atoi(label(m, "http_response_status_code"))
			return err == nil && code < 400
		}),
		DB: summaryFromHistogram(mfs, DBClientOperationDuration, func(m *dto.Metric) bool {
			return label(m, "error_type") == ""
		}),
		Outbound: summaryFromHistogram(mfs, HTTPClientRequestDuration, func(m *dto.Metric) bool {
			// 4xx/5xx 不设 error.type（状态码已表达），成功判定必须同时看状态码。
			code, err := strconv.Atoi(label(m, "http_response_status_code"))
			return label(m, "error_type") == "" && err == nil && code >= 200 && code < 400
		}),
		ActiveRequests: gaugeValue(mfs, HTTPServerActiveRequests),
	}
	o.HTTP.P95Ms = histogramP95MS(mfs, HTTPServerRequestDuration)
	o.DB.P95Ms = histogramP95MS(mfs, DBClientOperationDuration)
	o.Outbound.P95Ms = histogramP95MS(mfs, HTTPClientRequestDuration)
	return o
}

// summaryFromHistogram 从直方图派生总数、成功数与成功率。
//
// 计数的唯一来源是直方图的 SampleCount：语义约定不定义独立的请求计数器，
// 分摊到每个标签组合的 _count 之和就是总量。再单独维护一个 counter 只会
// 制造第二份可能对不上的事实。
func summaryFromHistogram(mfs []*dto.MetricFamily, name string, ok func(*dto.Metric) bool) Summary {
	s := Summary{}
	mf := findFamily(mfs, name)
	if mf == nil {
		return s
	}
	for _, m := range mf.GetMetric() {
		n := m.GetHistogram().GetSampleCount()
		s.Count += n
		if ok != nil && ok(m) {
			s.Successes += n
		}
	}
	s.Failures = s.Count - s.Successes
	if s.Count > 0 {
		s.SuccessRate = math.Round(float64(s.Successes)/float64(s.Count)*10000) / 100
	}
	return s
}

// MetricValue 从默认注册表读取某个指标的总值（所有标签组合求和）。
//
// 管理端页面用它读 go_* / process_* 等标准指标，避免再手写一遍
// runtime.ReadMemStats——那样会得到与 /metrics 不同步的第二份数据。
// counter 返回累计值，gauge 返回当前值，histogram/summary 返回样本数。
func MetricValue(name string) float64 {
	mfs, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		return 0
	}
	mf := findFamily(mfs, name)
	if mf == nil {
		return 0
	}
	var v float64
	for _, m := range mf.GetMetric() {
		switch mf.GetType() {
		case dto.MetricType_COUNTER:
			v += m.GetCounter().GetValue()
		case dto.MetricType_GAUGE:
			v += m.GetGauge().GetValue()
		case dto.MetricType_HISTOGRAM:
			v += float64(m.GetHistogram().GetSampleCount())
		case dto.MetricType_SUMMARY:
			v += float64(m.GetSummary().GetSampleCount())
		}
	}
	return v
}

func gaugeValue(mfs []*dto.MetricFamily, name string) int {
	mf := findFamily(mfs, name)
	if mf == nil {
		return 0
	}
	var v float64
	for _, m := range mf.GetMetric() {
		v += m.GetGauge().GetValue()
	}
	return int(v)
}

func histogramP95MS(mfs []*dto.MetricFamily, name string) float64 {
	mf := findFamily(mfs, name)
	if mf == nil {
		return 0
	}
	counts := make(map[float64]float64)
	var total float64
	for _, m := range mf.GetMetric() {
		for _, b := range m.GetHistogram().GetBucket() {
			upper := b.GetUpperBound()
			if math.IsInf(upper, 1) {
				total += float64(b.GetCumulativeCount())
				continue
			}
			counts[upper] += float64(b.GetCumulativeCount())
		}
	}
	// client_golang 的 Gather() 不带 +Inf 桶；用最大有限桶的累计值当总数。
	// 超出最大桶的样本本来也落在同一个桶外，对 P95 的影响可忽略。
	if total == 0 {
		for _, count := range counts {
			if count > total {
				total = count
			}
		}
	}
	if total == 0 || len(counts) == 0 {
		return 0
	}
	uppers := make([]float64, 0, len(counts))
	for upper := range counts {
		uppers = append(uppers, upper)
	}
	sort.Float64s(uppers)

	target := total * 0.95
	var prevUpper, prevCount float64
	for _, upper := range uppers {
		count := counts[upper]
		if count >= target {
			if count <= prevCount {
				return upper * 1000
			}
			frac := (target - prevCount) / (count - prevCount)
			return (prevUpper + frac*(upper-prevUpper)) * 1000
		}
		prevUpper, prevCount = upper, count
	}
	return uppers[len(uppers)-1] * 1000
}

func findFamily(mfs []*dto.MetricFamily, name string) *dto.MetricFamily {
	trimmed := strings.TrimSuffix(name, "_total")
	for _, mf := range mfs {
		got := mf.GetName()
		if got == name || got == trimmed || got+"_total" == name {
			return mf
		}
	}
	return nil
}

func label(m *dto.Metric, name string) string {
	for _, l := range m.GetLabel() {
		if l.GetName() == name {
			return l.GetValue()
		}
	}
	return ""
}
