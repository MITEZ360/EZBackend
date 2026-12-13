// Package telemetry 集中存放链路标识与 Prometheus 指标。
//
// 指标名固定在这里，避免中间件、数据库日志、HTTP 客户端各写一份字符串；
// Snapshot 只读默认注册表，供管理端展示本进程的累计概览，不引入外部存储。
package telemetry

import (
	"context"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	dto "github.com/prometheus/client_model/go"
)

// 指标名。Prometheus 的 counter 对外名通常带 _total，查找时两种写法都兼容。
const (
	HTTPRequestsTotal     = "tenon_http_requests_total"
	HTTPRequestDuration   = "tenon_http_request_duration_seconds"
	HTTPInflight          = "tenon_http_inflight_requests"
	BusinessOperations    = "tenon_business_operations_total"
	DBQueriesTotal        = "tenon_db_queries_total"
	DBQueryDuration       = "tenon_db_query_duration_seconds"
	OutboundRequestsTotal = "tenon_outbound_requests_total"
	OutboundRequestDur    = "tenon_outbound_request_duration_seconds"
)

type contextKey struct{}

// WithTraceID 把链路标识写进 context，供数据库日志与下游调用读取。
func WithTraceID(ctx context.Context, id string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, contextKey{}, id)
}

// TraceID 读取 context 中的链路标识。
func TraceID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if v, ok := ctx.Value(contextKey{}).(string); ok {
		return v
	}
	return ""
}

var buckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

var (
	httpRequests = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: HTTPRequestsTotal,
		Help: "HTTP 请求总数",
	}, []string{"method", "route", "status"})

	httpDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    HTTPRequestDuration,
		Help:    "HTTP 请求耗时分布",
		Buckets: buckets,
	}, []string{"method", "route"})

	httpInflight = promauto.NewGauge(prometheus.GaugeOpts{
		Name: HTTPInflight,
		Help: "当前处理中的请求数",
	})

	businessOps = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: BusinessOperations,
		Help: "业务操作计数（按模块与结果）",
	}, []string{"module", "result"})

	// 标签不含 SQL 文本或表名：语句模板千变万化，放进标签会打爆基数。
	dbQueries = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: DBQueriesTotal,
		Help: "数据库操作总数",
	}, []string{"operation", "result"})

	dbDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    DBQueryDuration,
		Help:    "数据库操作耗时分布",
		Buckets: buckets,
	}, []string{"operation", "result"})

	// target 只取服务名，不用完整 URL，避免把 query 参数带进标签。
	outboundRequests = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: OutboundRequestsTotal,
		Help: "出站 HTTP 调用总数",
	}, []string{"target", "result"})

	outboundDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    OutboundRequestDur,
		Help:    "出站 HTTP 调用耗时分布",
		Buckets: buckets,
	}, []string{"target", "result"})
)

// IncInflight / DecInflight 维护在途请求数。
func IncInflight() { httpInflight.Inc() }
func DecInflight() { httpInflight.Dec() }

// ObserveHTTP 记录一次入站请求。
func ObserveHTTP(method, route, status string, d time.Duration) {
	httpRequests.WithLabelValues(method, route, status).Inc()
	httpDuration.WithLabelValues(method, route).Observe(d.Seconds())
}

// ObserveBusiness 记录业务操作结果。
func ObserveBusiness(module, result string) {
	businessOps.WithLabelValues(module, result).Inc()
}

// ObserveDB 记录一次数据库操作。result 取 success / not_found / error。
func ObserveDB(operation, result string, d time.Duration) {
	dbQueries.WithLabelValues(operation, result).Inc()
	dbDuration.WithLabelValues(operation, result).Observe(d.Seconds())
}

// ObserveOutbound 记录一次出站 HTTP 调用。result 取 success / http_4xx /
// http_5xx / network_error / decode_error。
func ObserveOutbound(target, result string, d time.Duration) {
	if target == "" {
		target = "direct"
	}
	outboundRequests.WithLabelValues(target, result).Inc()
	outboundDuration.WithLabelValues(target, result).Observe(d.Seconds())
}

// Summary 是一组累计指标的可读视图。
type Summary struct {
	Total       uint64  `json:"total"`
	Success     uint64  `json:"success"`
	Failure     uint64  `json:"failure"`
	SuccessRate float64 `json:"successRate"`
	P95MS       float64 `json:"p95Ms"`
}

// Overview 是本进程自启动以来的累计概览。多实例聚合请直接抓 /metrics。
type Overview struct {
	HTTP     Summary `json:"http"`
	DB       Summary `json:"db"`
	Outbound Summary `json:"outbound"`
	Inflight int     `json:"inflight"`
}

// Snapshot 从默认 Prometheus 注册表读取当前值，不发网络请求。
func Snapshot() Overview {
	mfs, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		return Overview{}
	}
	o := Overview{
		HTTP: counterSummary(mfs, HTTPRequestsTotal, func(m *dto.Metric) bool {
			code, err := strconv.Atoi(label(m, "status"))
			return err == nil && code < 400
		}),
		DB: counterSummary(mfs, DBQueriesTotal, func(m *dto.Metric) bool {
			r := label(m, "result")
			return r == "success" || r == "not_found"
		}),
		Outbound: counterSummary(mfs, OutboundRequestsTotal, func(m *dto.Metric) bool {
			return label(m, "result") == "success"
		}),
		Inflight: gaugeValue(mfs, HTTPInflight),
	}
	o.HTTP.P95MS = histogramP95MS(mfs, HTTPRequestDuration)
	o.DB.P95MS = histogramP95MS(mfs, DBQueryDuration)
	o.Outbound.P95MS = histogramP95MS(mfs, OutboundRequestDur)
	return o
}

func counterSummary(mfs []*dto.MetricFamily, name string, success func(*dto.Metric) bool) Summary {
	s := Summary{}
	mf := findFamily(mfs, name)
	if mf == nil {
		return s
	}
	for _, m := range mf.GetMetric() {
		v := uint64(m.GetCounter().GetValue())
		s.Total += v
		if success != nil && success(m) {
			s.Success += v
		}
	}
	s.Failure = s.Total - s.Success
	if s.Total > 0 {
		s.SuccessRate = math.Round(float64(s.Success)/float64(s.Total)*10000) / 100
	}
	return s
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
