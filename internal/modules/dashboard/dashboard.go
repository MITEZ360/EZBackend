// Package dashboard 提供管理后台首页所需的统计数据。
package dashboard

import (
	"context"
	"encoding/json"
	"sort"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/cache"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	"github.com/MITEZ360/tenon/pkg/response"
	"github.com/MITEZ360/tenon/pkg/utils"
)

const overviewCacheTTL = 15 * time.Second

// Service 仪表盘业务。
//
// 文件/审计统计通过可选契约读取（file/audit 模块提供），不在本包直查
// 其它模块的表；模块被裁剪时按 0 展示，而不是触发缺表查询。
type Service struct {
	db         *gorm.DB
	cache      cache.Cache
	fileStats  modulekit.FileStats
	auditStats modulekit.AuditStats
}

// NewService 创建仪表盘服务。
func NewService(db *gorm.DB, c cache.Cache) *Service { return &Service{db: db, cache: c} }

// UseStatsProviders 注入可选统计提供方；缺失时对应指标按 0 展示。
func (s *Service) UseStatsProviders(files modulekit.FileStats, audit modulekit.AuditStats) {
	s.fileStats = files
	s.auditStats = audit
}

// Stats 概览指标。
type Stats struct {
	UserCount     int64 `json:"userCount"`
	ActiveUsers   int64 `json:"activeUsers"`
	RoleCount     int64 `json:"roleCount"`
	DeptCount     int64 `json:"deptCount"`
	FileCount     int64 `json:"fileCount"`
	TodayLogins   int64 `json:"todayLogins"`
	TodayOps      int64 `json:"todayOps"`
	OnlineCount   int64 `json:"onlineCount"`
	LoginFailures int64 `json:"loginFailures"`
}

// TrendPoint 趋势点。
type TrendPoint struct {
	Date   string `json:"date"`
	Logins int64  `json:"logins"`
	Ops    int64  `json:"ops"`
}

// Overview 仪表盘数据。
type Overview struct {
	Stats   Stats             `json:"stats"`
	Trend   []TrendPoint      `json:"trend"`
	Recent  []*model.LoginLog `json:"recent"`
	Notices []*model.Notice   `json:"notices"`
	Dist    []map[string]any  `json:"userDeptDist"`
}

// Overview 汇总仪表盘数据。结果做短时缓存，避免高频刷新穿透数据库。
func (s *Service) Overview(ctx context.Context) (*Overview, error) {
	const cacheKey = "dashboard:overview"
	if s.cache != nil {
		if raw, err := s.cache.Get(ctx, cacheKey); err == nil {
			var cached Overview
			if json.Unmarshal(raw, &cached) == nil {
				return &cached, nil
			}
		}
	}
	now := time.Now()
	start, end := utils.TodayRange(now)
	o := &Overview{}

	db := s.db.WithContext(ctx)
	db.Model(&model.User{}).Count(&o.Stats.UserCount)
	db.Model(&model.User{}).Where("status = 1").Count(&o.Stats.ActiveUsers)
	db.Model(&model.Role{}).Count(&o.Stats.RoleCount)
	db.Model(&model.Dept{}).Count(&o.Stats.DeptCount)

	if s.fileStats != nil {
		if n, err := s.fileStats.CountFiles(ctx); err == nil {
			o.Stats.FileCount = n
		}
	}
	from := utils.DaysAgo(now, 6)
	if s.auditStats != nil {
		if sum, err := s.auditStats.DashboardSummary(ctx, from, start, end); err == nil {
			o.Stats.TodayLogins = sum.TodayLogins
			o.Stats.LoginFailures = sum.LoginFailures
			o.Stats.TodayOps = sum.TodayOps
			o.Recent = sum.Recent
			o.Trend = buildTrend(from, sum.LoginByDay, sum.OpsByDay)
		}
	}
	if o.Trend == nil {
		o.Trend = buildTrend(from, nil, nil)
	}
	if o.Recent == nil {
		o.Recent = []*model.LoginLog{}
	}

	db.Model(&model.Session{}).Where("revoked = ? AND expires_at > ?", false, now).Count(&o.Stats.OnlineCount)
	db.Where("status = 1").Order("created_at DESC").Limit(5).Find(&o.Notices)

	type row struct {
		Name string
		N    int64
	}
	var rows []row
	db.Table("sys_user AS u").
		Select("d.name AS name, count(*) AS n").
		Joins("JOIN sys_dept AS d ON d.id = u.dept_id").
		Where("u.deleted_at IS NULL").
		Group("d.name").Order("n DESC").Limit(6).Scan(&rows)
	o.Dist = make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		o.Dist = append(o.Dist, map[string]any{"name": r.Name, "value": r.N})
	}
	if s.cache != nil {
		if b, err := json.Marshal(o); err == nil {
			_ = s.cache.Set(ctx, cacheKey, b, overviewCacheTTL)
		}
	}
	return o, nil
}

// buildTrend 按 7 天固定窗口拼装趋势，缺天补 0，前端图表按固定宽度绘制。
func buildTrend(from time.Time, logins, ops map[string]int64) []TrendPoint {
	out := make([]TrendPoint, 0, 7)
	for i := 0; i < 7; i++ {
		d := from.AddDate(0, 0, i).Format("2006-01-02")
		out = append(out, TrendPoint{Date: d, Logins: logins[d], Ops: ops[d]})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	return out
}

// Handler 仪表盘接口。
type Handler struct{ svc *Service }

// NewHandler 创建仪表盘处理器。
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// Overview 返回首页数据。
// KE:DATA dashboard.Overview
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary Overview
// @Tags 运维
// @Accept json
// @Produce json
// @Success 200 {object} response.Body{data=dashboard.Overview}
// @Failure 400 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 404 {object} map[string]interface{}
// @Failure 409 {object} map[string]interface{}
// @Failure 429 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Security BearerAuth
// @Router /api/v1/dashboard/overview [get]
// KE:SWAGGER-END
func (h *Handler) Overview(c *gin.Context) {
	o, err := h.svc.Overview(c.Request.Context())
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, o)
}
