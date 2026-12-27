package dashboard

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/glebarez/sqlite"

	"github.com/MITEZ360/tenon/internal/apitest"
	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/cache"
	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	"github.com/MITEZ360/tenon/pkg/utils"
)

func newTestService(t *testing.T) (*Service, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "dash.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.Role{}, &model.Dept{}, &model.File{},
		&model.LoginLog{}, &model.OperationLog{}, &model.Session{}, &model.Notice{}); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	c, err := cache.New(config.Redis{}, zap.NewNop())
	if err != nil {
		t.Fatalf("创建缓存失败: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	svc := NewService(db, c)
	svc.UseStatsProviders(&testFileStats{db: db}, &testAuditStats{db: db})
	return svc, db
}

type testFileStats struct{ db *gorm.DB }

func (t *testFileStats) CountFiles(ctx context.Context) (int64, error) {
	var n int64
	err := t.db.WithContext(ctx).Model(&model.File{}).Count(&n).Error
	return n, err
}

type testAuditStats struct{ db *gorm.DB }

func (t *testAuditStats) DashboardSummary(ctx context.Context, from, todayStart, todayEnd time.Time) (modulekit.AuditSummary, error) {
	out := modulekit.AuditSummary{LoginByDay: map[string]int64{}, OpsByDay: map[string]int64{}}
	db := t.db.WithContext(ctx)
	db.Model(&model.LoginLog{}).Where("created_at >= ? AND created_at < ? AND status = 1", todayStart, todayEnd).Count(&out.TodayLogins)
	db.Model(&model.LoginLog{}).Where("created_at >= ? AND created_at < ? AND status = 0", todayStart, todayEnd).Count(&out.LoginFailures)
	db.Model(&model.OperationLog{}).Where("created_at >= ? AND created_at < ?", todayStart, todayEnd).Count(&out.TodayOps)
	start := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, todayStart.Location())
	for d := start; d.Before(todayEnd); d = d.AddDate(0, 0, 1) {
		dayStart := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, todayStart.Location())
		dayEnd := dayStart.AddDate(0, 0, 1)
		key := dayStart.Format("2006-01-02")
		var logins, ops int64
		db.Model(&model.LoginLog{}).Where("created_at >= ? AND created_at < ? AND status = 1", dayStart, dayEnd).Count(&logins)
		db.Model(&model.OperationLog{}).Where("created_at >= ? AND created_at < ?", dayStart, dayEnd).Count(&ops)
		out.LoginByDay[key] = logins
		out.OpsByDay[key] = ops
	}
	var recent []*model.LoginLog
	db.Order("created_at DESC").Limit(8).Find(&recent)
	out.Recent = recent
	return out, nil
}

func mustCreate(t *testing.T, db *gorm.DB, v any) {
	t.Helper()
	if err := db.Create(v).Error; err != nil {
		t.Fatalf("写测试数据失败: %v", err)
	}
}

func TestOverviewCountsOnlyTodaysEvents(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	now := time.Now()
	start, _ := utils.TodayRange(now)

	// 用户 2 个（1 启用 1 停用）、角色 1、部门 1、文件 1
	mustCreate(t, db, &model.User{Base: model.Base{ID: "u1"}, Username: "a", Status: 1, DeptID: "d1"})
	mustCreate(t, db, &model.User{Base: model.Base{ID: "u2"}, Username: "b", Status: 0})
	mustCreate(t, db, &model.Role{Base: model.Base{ID: "r1"}, Code: "ops", Name: "运维", Status: 1})
	mustCreate(t, db, &model.Dept{Base: model.Base{ID: "d1"}, Name: "研发部", Status: 1})
	mustCreate(t, db, &model.File{Base: model.Base{ID: "f1"}, Name: "a.txt", Path: "/a", URL: "/a"})

	// 今天的成功登录 1 次、失败 1 次；昨天的成功登录不该算进「今日」
	mustCreate(t, db, &model.LoginLog{ID: "l1", Username: "a", Status: 1,
		CreatedAt: start.Add(time.Hour)})
	mustCreate(t, db, &model.LoginLog{ID: "l2", Username: "a", Status: 0,
		CreatedAt: start.Add(2 * time.Hour)})
	mustCreate(t, db, &model.LoginLog{ID: "l3", Username: "a", Status: 1,
		CreatedAt: start.Add(-25 * time.Hour)})
	// 今日操作日志 1 条
	mustCreate(t, db, &model.OperationLog{ID: "o1", Module: "用户", Status: 200,
		CreatedAt: start.Add(time.Minute)})
	// 在线会话：1 个未撤销且未过期，1 个已撤销
	mustCreate(t, db, &model.Session{ID: "s1", Revoked: false, ExpiresAt: now.Add(time.Hour)})
	mustCreate(t, db, &model.Session{ID: "s2", Revoked: true, ExpiresAt: now.Add(time.Hour)})
	// 公告：只取启用的
	mustCreate(t, db, &model.Notice{Base: model.Base{ID: "n1"}, Title: "启用公告", Status: 1})
	mustCreate(t, db, &model.Notice{Base: model.Base{ID: "n2"}, Title: "草稿", Status: 0})

	o, err := svc.Overview(ctx)
	if err != nil {
		t.Fatalf("概览失败: %v", err)
	}
	if o.Stats.UserCount != 2 || o.Stats.ActiveUsers != 1 {
		t.Fatalf("用户统计不对: %+v", o.Stats)
	}
	if o.Stats.RoleCount != 1 || o.Stats.DeptCount != 1 || o.Stats.FileCount != 1 {
		t.Fatalf("基础计数不对: %+v", o.Stats)
	}
	if o.Stats.TodayLogins != 1 {
		t.Fatalf("今日登录只该算当天的成功登录，实际 %d", o.Stats.TodayLogins)
	}
	if o.Stats.LoginFailures != 1 {
		t.Fatalf("今日失败登录应为 1，实际 %d", o.Stats.LoginFailures)
	}
	if o.Stats.TodayOps != 1 {
		t.Fatalf("今日操作应为 1，实际 %d", o.Stats.TodayOps)
	}
	if o.Stats.OnlineCount != 1 {
		t.Fatalf("在线数只算未撤销且未过期，实际 %d", o.Stats.OnlineCount)
	}
	if len(o.Notices) != 1 || o.Notices[0].ID != "n1" {
		t.Fatalf("公告只应含启用项: %+v", o.Notices)
	}
}

func TestTrendAlwaysHasSevenDaysInOrder(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()

	// 空库也要给出 7 个连续日期：前端图表按固定宽度画，缺天会让折线错位
	o, err := svc.Overview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Trend) != 7 {
		t.Fatalf("趋势应有 7 天，实际 %d", len(o.Trend))
	}
	for i := 1; i < len(o.Trend); i++ {
		if o.Trend[i-1].Date >= o.Trend[i].Date {
			t.Fatalf("趋势日期未按升序排列: %v", o.Trend)
		}
	}
	last := time.Now().Format("2006-01-02")
	if o.Trend[6].Date != last {
		t.Fatalf("最后一天应是今天 %s，实际 %s", last, o.Trend[6].Date)
	}
	for _, p := range o.Trend {
		if p.Logins != 0 || p.Ops != 0 {
			t.Fatalf("空库下每天的计数都应为 0: %+v", p)
		}
	}
}

func TestTrendGroupsByDay(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	now := time.Now()
	start, _ := utils.TodayRange(now)

	// 今天 2 次成功登录 + 1 次操作
	for i, id := range []string{"l1", "l2"} {
		mustCreate(t, db, &model.LoginLog{ID: id, Username: "a", Status: 1,
			CreatedAt: start.Add(time.Duration(i) * time.Hour)})
	}
	mustCreate(t, db, &model.OperationLog{ID: "o1", Module: "用户", Status: 200,
		CreatedAt: start.Add(time.Minute)})

	o, _ := svc.Overview(ctx)
	today := o.Trend[len(o.Trend)-1]
	if today.Logins != 2 || today.Ops != 1 {
		t.Fatalf("今日聚合不对: %+v", today)
	}
	// 昨天不该被算进来
	if o.Trend[len(o.Trend)-2].Logins != 0 {
		t.Fatalf("昨天不该有登录记录: %+v", o.Trend[len(o.Trend)-2])
	}
}

func TestRecentLoginsCappedAndDistAggregated(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	start, _ := utils.TodayRange(time.Now())

	// 12 条登录记录，接口只回最近 8 条
	for i := 0; i < 12; i++ {
		mustCreate(t, db, &model.LoginLog{ID: "l" + string(rune('a'+i)), Username: "a", Status: 1,
			CreatedAt: start.Add(time.Duration(i) * time.Minute)})
	}

	mustCreate(t, db, &model.Dept{Base: model.Base{ID: "d1"}, Name: "研发部", Status: 1})
	mustCreate(t, db, &model.Dept{Base: model.Base{ID: "d2"}, Name: "市场部", Status: 1})
	for i, dept := range []string{"d1", "d1", "d1", "d2"} {
		mustCreate(t, db, &model.User{Base: model.Base{ID: "u" + string(rune('a'+i))},
			Username: "u" + string(rune('a'+i)), Status: 1, DeptID: dept})
	}

	o, err := svc.Overview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Recent) != 8 {
		t.Fatalf("最近登录应限制 8 条，实际 %d", len(o.Recent))
	}
	if len(o.Dist) != 2 {
		t.Fatalf("部门分布应有 2 项，实际 %v", o.Dist)
	}
	// 按人数降序：研发部 3 人排第一
	if o.Dist[0]["name"] != "研发部" || o.Dist[0]["value"] != int64(3) {
		t.Fatalf("部门分布排序或计数不对: %v", o.Dist)
	}
}

func TestDistSkipsUsersWithoutDept(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	mustCreate(t, db, &model.User{Base: model.Base{ID: "u1"}, Username: "a", Status: 1})

	o, err := svc.Overview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// 没有部门的用户不该产生一条 name="" 的分布项
	if len(o.Dist) != 0 {
		t.Fatalf("无部门用户不该进分布: %v", o.Dist)
	}
	if o.Dist == nil {
		t.Fatal("dist 应是空数组而不是 null（前端会直接遍历）")
	}
}

func TestHandlerOverview(t *testing.T) {
	svc, _ := newTestService(t)
	h := NewHandler(svc)

	w, env := apitest.Call(t, h.Overview, "GET", "/dashboard/overview", "", nil)
	apitest.Expect(t, w, env, 200)
	var o Overview
	apitest.Decode(t, env, &o)
	if len(o.Trend) != 7 {
		t.Fatalf("接口应回 7 天趋势，实际 %d", len(o.Trend))
	}
}
