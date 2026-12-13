// Package monitor 提供服务监控信息：运行时、数据库连接池、缓存与路由清单。
package monitor

import (
	"context"
	"runtime"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/MITEZ360/tenon/internal/middleware"
	"github.com/MITEZ360/tenon/internal/platform/cache"
	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/internal/platform/database"
	"github.com/MITEZ360/tenon/pkg/response"
	"github.com/MITEZ360/tenon/pkg/telemetry"
)

// Service 监控业务。
type Service struct {
	db      *gorm.DB
	cache   cache.Cache
	cfg     *config.Config
	started time.Time
	routes  func() []RouteInfo
	restart func()
}

// SysInfo 系统信息。
//
// 命名原则：每个数值都能在 /metrics 找到对应指标，单位写进字段名
// （Bytes / Seconds），展示层负责换算成 MB、时长文案。这样接口、指标、页面
// 三处不会出现「有的地方是 MB、有的地方是字节」的口径漂移。
type SysInfo struct {
	App       AppInfo      `json:"app"`
	Runtime   RuntimeInfo  `json:"runtime"`
	Database  DatabaseInfo `json:"database"`
	Cache     KindInfo     `json:"cache"`
	RateLimit KindInfo     `json:"rateLimit"`
	Storage   KindInfo     `json:"storage"`
	HTTP      HTTPInfo     `json:"http"`
}

// AppInfo 应用标识与运行时长。
type AppInfo struct {
	Name          string `json:"name"`
	Version       string `json:"version"`
	Env           string `json:"env"`
	Mode          string `json:"mode"`
	StartedAt     string `json:"startedAt"`
	UptimeSeconds int64  `json:"uptimeSeconds"`
}

// RuntimeInfo 进程运行时指标，来源为 go_* / process_* 标准指标。
type RuntimeInfo struct {
	GoVersion string `json:"goVersion"`
	OS        string `json:"os"`
	Arch      string `json:"arch"`
	// CPUCores 是核数（runtime.NumCPU），不是使用率；使用率见 CPUSecondsTotal。
	CPUCores int `json:"cpuCores"`
	// Goroutines ← go_goroutines
	Goroutines int `json:"goroutines"`
	// HeapAllocBytes ← go_memstats_heap_alloc_bytes
	HeapAllocBytes uint64 `json:"heapAllocBytes"`
	// AllocBytes ← go_memstats_alloc_bytes
	AllocBytes uint64 `json:"allocBytes"`
	// SysBytes ← go_memstats_sys_bytes
	SysBytes uint64 `json:"sysBytes"`
	// GCCycles ← go_gc_duration_seconds_count（GC 次数）
	GCCycles uint64 `json:"gcCycles"`
	// CPUSecondsTotal ← process_cpu_seconds_total（累计秒数，取差值得使用率）
	CPUSecondsTotal float64 `json:"cpuSecondsTotal"`
	// ResidentMemoryBytes ← process_resident_memory_bytes
	ResidentMemoryBytes uint64 `json:"residentMemoryBytes"`
	// OpenFileDescriptors ← process_open_fds
	OpenFileDescriptors int `json:"openFileDescriptors"`
}

// DatabaseInfo 数据库标识与连接池。
type DatabaseInfo struct {
	Driver  string             `json:"driver"`
	Version string             `json:"version"`
	Pool    database.PoolStats `json:"pool"`
	// PoolError 取不到连接池时给出原因，不静默返回零值。
	PoolError string `json:"poolError,omitempty"`
}

// KindInfo 组件类型（缓存 / 限流 / 存储）。
type KindInfo struct {
	Kind string `json:"kind"`
}

// HTTPInfo HTTP 服务概况。
type HTTPInfo struct {
	Routes int `json:"routes"`
	Port   int `json:"port"`
}

// RouteInfo 路由信息。
type RouteInfo struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Name   string `json:"name,omitempty"`
}

// NewService 创建监控服务。restart 为可选回调，用于管理端触发原地重启。
func NewService(db *gorm.DB, c cache.Cache, cfg *config.Config, routes func() []RouteInfo, restart ...func()) *Service {
	s := &Service{db: db, cache: c, cfg: cfg, started: time.Now(), routes: routes}
	if len(restart) > 0 {
		s.restart = restart[0]
	}
	return s
}

// System 返回系统概览。
func (s *Service) System(ctx context.Context) SysInfo {
	sqlStats, poolErr := database.Stats(s.db)
	var version string
	_ = s.db.WithContext(ctx).Raw("SELECT sqlite_version()").Scan(&version).Error
	if version == "" {
		version = s.cfg.DB.ResolveDriver()
	}
	info := SysInfo{
		App: AppInfo{
			Name: s.cfg.App.Name, Version: s.cfg.App.Version, Env: s.cfg.App.Env,
			Mode: s.cfg.Micro.Mode, StartedAt: s.started.Format(time.RFC3339),
			UptimeSeconds: int64(time.Since(s.started).Seconds()),
		},
		Runtime: RuntimeInfo{
			GoVersion: runtime.Version(),
			OS:        runtime.GOOS,
			Arch:      runtime.GOARCH,
			CPUCores:  runtime.NumCPU(),
			// 以下全部读标准指标，与 /metrics 同源，不另跑一遍 ReadMemStats。
			Goroutines:          int(telemetry.MetricValue("go_goroutines")),
			HeapAllocBytes:      uint64(telemetry.MetricValue("go_memstats_heap_alloc_bytes")),
			AllocBytes:          uint64(telemetry.MetricValue("go_memstats_alloc_bytes")),
			SysBytes:            uint64(telemetry.MetricValue("go_memstats_sys_bytes")),
			GCCycles:            uint64(telemetry.MetricValue("go_gc_duration_seconds_count")),
			CPUSecondsTotal:     telemetry.MetricValue("process_cpu_seconds_total"),
			ResidentMemoryBytes: uint64(telemetry.MetricValue("process_resident_memory_bytes")),
			OpenFileDescriptors: int(telemetry.MetricValue("process_open_fds")),
		},
		Database: DatabaseInfo{
			Driver: s.cfg.DB.ResolveDriver(), Version: version, Pool: sqlStats,
		},
		Cache:     KindInfo{Kind: s.cache.Kind()},
		RateLimit: KindInfo{Kind: s.cfg.CacheKindHint()},
		Storage:   KindInfo{Kind: s.cfg.Storage.Kind()},
		HTTP:      HTTPInfo{Routes: len(s.routes()), Port: s.cfg.Server.Port},
	}
	if poolErr != nil {
		info.Database.PoolError = poolErr.Error()
	}
	return info
}

// Overview 返回本进程自启动以来的累计调用概览。
// 多实例聚合请直接抓 /metrics，这里只看当前实例，避免引入 Prometheus 查询依赖。
func (s *Service) Overview() telemetry.Overview { return telemetry.Snapshot() }

// Handler 监控接口。
type Handler struct{ svc *Service }

// NewHandler 创建监控处理器。
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// System 系统信息。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary System
// @Tags 运维
// @Accept json
// @Produce json
// @Success 200 {object} map[string]interface{}
// @Failure 400 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 404 {object} map[string]interface{}
// @Failure 409 {object} map[string]interface{}
// @Failure 429 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Security BearerAuth
// @Router /api/v1/monitor/system [get]
// KE:SWAGGER-END
func (h *Handler) System(c *gin.Context) {
	response.OK(c, h.svc.System(c.Request.Context()))
}

// Overview 本实例累计调用概览。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary Overview
// @Tags 运维
// @Accept json
// @Produce json
// @Success 200 {object} map[string]interface{}
// @Failure 400 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 404 {object} map[string]interface{}
// @Failure 409 {object} map[string]interface{}
// @Failure 429 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Security BearerAuth
// @Router /api/v1/monitor/overview [get]
// KE:SWAGGER-END
func (h *Handler) Overview(c *gin.Context) {
	response.OK(c, h.svc.Overview())
}

// Routes 路由清单。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary Routes
// @Tags 运维
// @Accept json
// @Produce json
// @Success 200 {object} map[string]interface{}
// @Failure 400 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 404 {object} map[string]interface{}
// @Failure 409 {object} map[string]interface{}
// @Failure 429 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Security BearerAuth
// @Router /api/v1/monitor/routes [get]
// KE:SWAGGER-END
func (h *Handler) Routes(c *gin.Context) {
	response.OK(c, h.svc.routes())
}

// Restart 管理端触发服务重启。先返回应答，再异步执行，避免优雅停机等待当前请求。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary Restart
// @Tags 运维
// @Accept json
// @Produce json
// @Param body body map[string]interface{} false "请求参数"
// @Success 200 {object} map[string]interface{}
// @Failure 400 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 404 {object} map[string]interface{}
// @Failure 409 {object} map[string]interface{}
// @Failure 429 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Security BearerAuth
// @Router /api/v1/monitor/restart [post]
// KE:SWAGGER-END
func (h *Handler) Restart(c *gin.Context) {
	middleware.AuditInfo(c, "运维", "重启服务")
	response.OK(c, gin.H{"message": "重启指令已受理，服务正在重新拉起"})
	go func() {
		// 留出时间让响应与审计事件写出，再关闭监听并重新执行进程。
		time.Sleep(400 * time.Millisecond)
		if h.svc.restart != nil {
			h.svc.restart()
		}
	}()
}
