package audit

import (
	"context"
	"time"


	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
)

// DashboardSummary 实现 modulekit.AuditStats：按天分桶计数 + 今日日累计 +
// 最近登录记录，避免工作台把七天全量日志拉回内存聚合。
func (s *Service) DashboardSummary(ctx context.Context, from, todayStart, todayEnd time.Time) (modulekit.AuditSummary, error) {
	out := modulekit.AuditSummary{
		LoginByDay: map[string]int64{},
		OpsByDay:   map[string]int64{},
	}
	db := s.db.WithContext(ctx)
	if err := db.Model(&model.LoginLog{}).
		Where("created_at >= ? AND created_at < ? AND status = 1", todayStart, todayEnd).
		Count(&out.TodayLogins).Error; err != nil {
		return out, err
	}
	if err := db.Model(&model.LoginLog{}).
		Where("created_at >= ? AND created_at < ? AND status = 0", todayStart, todayEnd).
		Count(&out.LoginFailures).Error; err != nil {
		return out, err
	}
	if err := db.Model(&model.OperationLog{}).
		Where("created_at >= ? AND created_at < ?", todayStart, todayEnd).
		Count(&out.TodayOps).Error; err != nil {
		return out, err
	}
	// 按天范围各自 COUNT：三种方言 SQL 完全一致，且不随历史日志量增长内存。
	start := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, from.Location())
	loc := todayStart.Location()
	for d := start; d.Before(todayEnd); d = d.AddDate(0, 0, 1) {
		dayStart := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, loc)
		dayEnd := dayStart.AddDate(0, 0, 1)
		key := dayStart.Format("2006-01-02")
		var logins, ops int64
		if err := db.Model(&model.LoginLog{}).
			Where("created_at >= ? AND created_at < ? AND status = 1", dayStart, dayEnd).
			Count(&logins).Error; err != nil {
			return out, err
		}
		if err := db.Model(&model.OperationLog{}).
			Where("created_at >= ? AND created_at < ?", dayStart, dayEnd).
			Count(&ops).Error; err != nil {
			return out, err
		}
		out.LoginByDay[key] = logins
		out.OpsByDay[key] = ops
	}
	var recent []*model.LoginLog
	if err := db.Order("created_at DESC").Limit(8).Find(&recent).Error; err != nil {
		return out, err
	}
	out.Recent = recent
	return out, nil
}

// 确保 *Service 满足工作台统计契约（编译期检查）。
var _ modulekit.AuditStats = (*Service)(nil)

