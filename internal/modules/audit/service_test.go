package audit

import (
	"context"
	"fmt"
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
	"github.com/MITEZ360/tenon/pkg/errs"
	"github.com/MITEZ360/tenon/pkg/query"
)

func newTestService(t *testing.T) (*Service, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "audit.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	if err := db.AutoMigrate(&model.LoginLog{}, &model.OperationLog{},
		&model.Session{}, &model.User{}); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	c, err := cache.New(config.Redis{}, zap.NewNop())
	if err != nil {
		t.Fatalf("创建缓存失败: %v", err)
	}
	s := NewService(db, c, zap.NewNop())
	t.Cleanup(func() {
		s.Close()
		_ = c.Close()
	})
	return s, db
}

func mustCreate(t *testing.T, db *gorm.DB, v any) {
	t.Helper()
	if err := db.Create(v).Error; err != nil {
		t.Fatalf("写测试数据失败: %v", err)
	}
}

func params() *query.Params {
	return &query.Params{Page: 1, PageSize: 20, Filters: map[string]string{}}
}

func TestPushFlushesOnClose(t *testing.T) {
	svc, db := newTestService(t)

	svc.Push(&model.OperationLog{ID: "o1", Module: "用户", Action: "新增", Path: "/users", Status: 200})
	svc.Push(&model.OperationLog{ID: "o2", Module: "用户", Action: "删除", Path: "/users", Status: 200})
	// Close 必须把队列里剩下的写进去：进程退出时丢日志等于审计断档
	svc.Close()

	var n int64
	db.Model(&model.OperationLog{}).Count(&n)
	if n != 2 {
		t.Fatalf("关闭前应把队列落盘，实际写入 %d 条", n)
	}
}

func TestPushIsNonBlockingWhenQueueFull(t *testing.T) {
	svc, _ := newTestService(t)
	// 队列容量 1024；塞满之后继续投递必须立刻返回，不能把业务请求拖死
	for i := 0; i < cap(svc.ch)+10; i++ {
		svc.Push(&model.OperationLog{ID: fmt.Sprintf("o%d", i), Path: "/x"})
	}
	svc.Close()
}

func TestLoginLogsFilterAndSearch(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	mustCreate(t, db, &model.LoginLog{ID: "l1", Username: "alice", IP: "10.0.0.1", Status: 1,
		Message: "登录成功", CreatedAt: time.Now()})
	mustCreate(t, db, &model.LoginLog{ID: "l2", Username: "bob", IP: "10.0.0.2", Status: 0,
		Message: "密码错误", CreatedAt: time.Now()})

	p := params()
	p.Filters["status"] = "0"
	list, total, err := svc.LoginLogs(ctx, p)
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if total != 1 || list[0].Username != "bob" {
		t.Fatalf("状态过滤不对: total=%d list=%+v", total, list)
	}

	p = params()
	p.Keyword = "密码"
	_, total, _ = svc.LoginLogs(ctx, p)
	if total != 1 {
		t.Fatalf("关键字应能搜到失败原因，实际 %d", total)
	}
}

func TestOperationLogsListAndDetail(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	mustCreate(t, db, &model.OperationLog{ID: "o1", Module: "用户", Action: "新增",
		Username: "alice", Method: "POST", Path: "/users", Status: 200,
		Request: `{"a":1}`, Response: `{"code":0}`, CreatedAt: time.Now()})

	list, total, err := svc.OperationLogs(ctx, params())
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if total != 1 || list[0].Module != "用户" {
		t.Fatalf("列表不对: total=%d", total)
	}
	// 列表不带请求/响应正文（可能很大），详情才带
	if list[0].Request != "" {
		t.Fatalf("列表不该返回请求正文，实际 %q", list[0].Request)
	}

	detail, err := svc.GetOperationLog(ctx, "o1")
	if err != nil {
		t.Fatalf("详情失败: %v", err)
	}
	if detail.Request == "" || detail.Response == "" {
		t.Fatal("详情应带请求与响应正文")
	}

	if _, err := svc.GetOperationLog(ctx, "nope"); !isCode(err, errs.CodeNotFound) {
		t.Fatalf("不存在应 404，实际 %v", err)
	}
}

func TestClearLogs(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	old := time.Now().AddDate(0, 0, -40)
	mustCreate(t, db, &model.LoginLog{ID: "old", Username: "a", CreatedAt: old})
	mustCreate(t, db, &model.LoginLog{ID: "new", Username: "a", CreatedAt: time.Now()})
	mustCreate(t, db, &model.OperationLog{ID: "o-old", Module: "x", CreatedAt: old})
	mustCreate(t, db, &model.OperationLog{ID: "o-new", Module: "x", CreatedAt: time.Now()})

	n, err := svc.ClearLoginLogs(ctx, 30)
	if err != nil {
		t.Fatalf("清理失败: %v", err)
	}
	if n != 1 {
		t.Fatalf("只该清掉 40 天前那条，实际 %d", n)
	}
	n, err = svc.ClearOperationLogs(ctx, 30)
	if err != nil || n != 1 {
		t.Fatalf("操作日志清理不对: n=%d err=%v", n, err)
	}

	// days <= 0 时按 30 天兜底，而不是「清空全部」
	mustCreate(t, db, &model.LoginLog{ID: "recent", Username: "a", CreatedAt: time.Now().AddDate(0, 0, -5)})
	if n, _ := svc.ClearLoginLogs(ctx, 0); n != 0 {
		t.Fatalf("days=0 应回落到 30 天、不误删近期日志，实际清了 %d", n)
	}
}

func TestOnlineAndKick(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	mustCreate(t, db, &model.User{Base: model.Base{ID: "u1"}, Username: "alice", Nickname: "爱丽丝", Status: 1})
	mustCreate(t, db, &model.Session{ID: "s1", UserID: "u1", Revoked: false,
		ExpiresAt: time.Now().Add(time.Hour), IP: "10.0.0.1",
		LastSeenAt: time.Now(), CreatedAt: time.Now()})
	// 已撤销的会话不算在线
	mustCreate(t, db, &model.Session{ID: "s2", UserID: "u1", Revoked: true,
		ExpiresAt: time.Now().Add(time.Hour)})
	// 已过期也不算
	mustCreate(t, db, &model.Session{ID: "s3", UserID: "u1", Revoked: false,
		ExpiresAt: time.Now().Add(-time.Hour)})

	list, total, err := svc.Online(ctx, params())
	if err != nil {
		t.Fatalf("在线列表失败: %v", err)
	}
	if total != 1 || list[0].ID != "s1" {
		t.Fatalf("在线会话应为 1 条，实际 total=%d", total)
	}
	if list[0].Username != "alice" || list[0].Nickname != "爱丽丝" {
		t.Fatalf("应带出用户名与昵称: %+v", list[0])
	}

	// 关键字能按用户名搜
	p := params()
	p.Keyword = "ali"
	_, total, _ = svc.Online(ctx, p)
	if total != 1 {
		t.Fatalf("按用户名搜索应命中，实际 %d", total)
	}

	if err := svc.Kick(ctx, "s1"); err != nil {
		t.Fatalf("强制下线失败: %v", err)
	}
	_, total, _ = svc.Online(ctx, params())
	if total != 0 {
		t.Fatalf("下线后不该再出现在在线列表，实际 %d", total)
	}

	if err := svc.Kick(ctx, "s1"); !isCode(err, errs.CodeNotFound) {
		t.Fatalf("重复下线应 404，实际 %v", err)
	}
}

func TestCleanupSessions(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	mustCreate(t, db, &model.Session{ID: "old", ExpiresAt: time.Now().AddDate(0, 0, -30)})
	mustCreate(t, db, &model.Session{ID: "new", ExpiresAt: time.Now().Add(time.Hour)})

	n, err := svc.CleanupSessions(ctx, 7)
	if err != nil {
		t.Fatalf("清理失败: %v", err)
	}
	if n != 1 {
		t.Fatalf("只该清掉过期很久的，实际 %d", n)
	}
	if n, _ := svc.CleanupSessions(ctx, 0); n != 0 {
		t.Fatalf("days=0 应回落到 7 天默认值，实际清了 %d", n)
	}
}

func isCode(err error, code int) bool {
	e, ok := err.(*errs.Error)
	return ok && e.Code == code
}

/* ---------------------------------------------------------------- 接口层 */

func TestHandlerLogEndpoints(t *testing.T) {
	svc, db := newTestService(t)
	h := NewHandler(svc)
	mustCreate(t, db, &model.LoginLog{ID: "l1", Username: "alice", Status: 1, CreatedAt: time.Now()})
	mustCreate(t, db, &model.OperationLog{ID: "o1", Module: "用户", Path: "/users", CreatedAt: time.Now()})

	w, env := apitest.Call(t, h.LoginLogs, "GET", "/audit/logins?page=1&page_size=10", "", nil)
	apitest.Expect(t, w, env, 200)

	w, env = apitest.Call(t, h.OperationLogs, "GET", "/audit/operations", "", nil)
	apitest.Expect(t, w, env, 200)

	w, env = apitest.Call(t, h.OperationLogDetail, "GET", "/audit/operations/o1", "", apitest.Path("o1"))
	apitest.Expect(t, w, env, 200)

	w, _ = apitest.Call(t, h.OperationLogDetail, "GET", "/audit/operations/nope", "", apitest.Path("nope"))
	if w.Code != 404 {
		t.Fatalf("详情不存在应 404，实际 %d", w.Code)
	}
}

// TestTraceLogsRestoresRequestSequence 一次请求的动作要能按链路号还原成序列。
func TestTraceLogsRestoresRequestSequence(t *testing.T) {
	svc, db := newTestService(t)
	base := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	// 同一条链路的两步动作，故意倒序写入：结果必须按时间正序，不能按写入顺序
	mustCreate(t, db, &model.OperationLog{ID: "t2", TraceID: "tr-1", Action: "更新", CreatedAt: base.Add(time.Second)})
	mustCreate(t, db, &model.OperationLog{ID: "t1", TraceID: "tr-1", Action: "新增", CreatedAt: base})
	// 另一条链路，不应混进来
	mustCreate(t, db, &model.OperationLog{ID: "o9", TraceID: "tr-9", Action: "删除", CreatedAt: base})

	got, err := svc.TraceLogs(context.Background(), "tr-1")
	if err != nil {
		t.Fatalf("按链路查询失败: %v", err)
	}
	if len(got) != 2 || got[0].ID != "t1" || got[1].ID != "t2" {
		t.Fatalf("应返回该链路两条且按时间正序，实际 %+v", got)
	}
}

// TestTraceLogsRejectsEmpty 空链路号是参数错误，不是「查全部」。
func TestTraceLogsRejectsEmpty(t *testing.T) {
	svc, _ := newTestService(t)
	if _, err := svc.TraceLogs(context.Background(), "  "); err == nil {
		t.Fatal("空链路号应报错")
	}
}

// TestOperationLogsKeywordMatchesTrace 搜索框能直接粘链路号定位。
func TestOperationLogsKeywordMatchesTrace(t *testing.T) {
	svc, db := newTestService(t)
	mustCreate(t, db, &model.OperationLog{ID: "k1", TraceID: "tr-abc", Path: "/api/v1/users"})
	mustCreate(t, db, &model.OperationLog{ID: "k2", TraceID: "tr-xyz", Path: "/api/v1/roles"})

	p := params()
	p.Keyword = "tr-abc"
	list, total, err := svc.OperationLogs(context.Background(), p)
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if total != 1 || len(list) != 1 || list[0].ID != "k1" {
		t.Fatalf("关键字应命中链路号，实际 total=%d list=%+v", total, list)
	}
}

// TestOperationLogsFilterByTrace 精确过滤与关键字两条路径都要能用：
// 前者给页面上的筛选器，后者给「粘一串就搜」的输入框。
func TestOperationLogsFilterByTrace(t *testing.T) {
	svc, db := newTestService(t)
	mustCreate(t, db, &model.OperationLog{ID: "f1", TraceID: "tr-1"})
	mustCreate(t, db, &model.OperationLog{ID: "f2", TraceID: "tr-2"})

	p := params()
	p.Filters["trace_id"] = "tr-2"
	list, total, err := svc.OperationLogs(context.Background(), p)
	if err != nil {
		t.Fatalf("过滤失败: %v", err)
	}
	if total != 1 || len(list) != 1 || list[0].ID != "f2" {
		t.Fatalf("trace_id 过滤应命中一条，实际 total=%d list=%+v", total, list)
	}
}
