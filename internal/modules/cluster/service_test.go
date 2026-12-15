package cluster

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/MITEZ360/tenon/internal/apitest"
	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/pkg/errs"
)

type stubCfgSvc struct {
	ver       int64
	applied   int
	reloadErr error
	reloads   int
}

func (s *stubCfgSvc) Version(context.Context) int64 { return s.ver }
func (s *stubCfgSvc) Reload(context.Context) (int, error) {
	s.reloads++
	if s.reloadErr != nil {
		return 0, s.reloadErr
	}
	return s.applied, nil
}

func newTestDB(t *testing.T, migrate bool) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/cluster.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	if migrate {
		if err := db.AutoMigrate(&model.ClusterNode{}, &model.ClusterCommand{}, &model.ClusterCommandTarget{}); err != nil {
			t.Fatalf("建表失败: %v", err)
		}
	}
	return db
}

func testCfg() *config.Config {
	cfg := &config.Config{}
	cfg.App.Version = "1.2.3"
	cfg.Server.Port = 8080
	cfg.Cluster.Enabled = true
	cfg.Cluster.Heartbeat = time.Hour // 测试里不依赖定时触发，避免等待
	cfg.Cluster.OfflineAfter = 30 * time.Second
	return cfg
}

func newTestService(t *testing.T, enabled bool) (*Service, *gorm.DB, *stubCfgSvc) {
	t.Helper()
	db := newTestDB(t, true)
	cfg := testCfg()
	cfg.Cluster.Enabled = enabled
	cfg.Runtime.InstanceID = "node-a"
	cfg.Cluster.Name = "主节点"
	cfg.Cluster.AdvertiseAddr = "10.0.0.8:9443"
	stub := &stubCfgSvc{ver: 5, applied: 1}
	svc := NewService(db, cfg, zap.NewNop(), stub, nil)
	return svc, db, stub
}

func TestNewServiceIdentity(t *testing.T) {
	db := newTestDB(t, false)
	cfg := testCfg()
	cfg.Server.Port = 18080
	cfg.Runtime.InstanceID = "node-x"
	svc := NewService(db, cfg, zap.NewNop(), &stubCfgSvc{}, nil)
	if svc.NodeID() != "node-x" || svc.nodeName != "node-x" {
		t.Fatalf("显式 instance_id 应作为身份与默认名称: id=%q name=%q", svc.NodeID(), svc.nodeName)
	}
	if svc.Mode() != "cluster" {
		t.Fatalf("enabled=true 时 Mode 应为 cluster，实际 %q", svc.Mode())
	}

	// 未配 instance_id / name 时：默认 host:port；advertise 带端口覆盖 host 与 port
	cfg2 := testCfg()
	cfg2.Server.Port = 18080
	cfg2.Cluster.AdvertiseAddr = "10.0.0.9:9090"
	svc2 := NewService(db, cfg2, zap.NewNop(), &stubCfgSvc{}, nil)
	if svc2.NodeID() != "10.0.0.9:9090" || svc2.host != "10.0.0.9" || svc2.port != 9090 {
		t.Fatalf("advertise 解析错误: id=%q host=%q port=%d", svc2.NodeID(), svc2.host, svc2.port)
	}
	// advertise 不带端口：只换 host，端口沿用 server.port
	cfg3 := testCfg()
	cfg3.Server.Port = 18080
	cfg3.Cluster.AdvertiseAddr = "10.0.0.10"
	cfg3.Cluster.Name = "worker"
	svc3 := NewService(db, cfg3, zap.NewNop(), &stubCfgSvc{}, nil)
	if svc3.host != "10.0.0.10" || svc3.port != 18080 || svc3.NodeID() != "10.0.0.10:18080" || svc3.nodeName != "worker" {
		t.Fatalf("无端口 advertise 解析错误: host=%q port=%d id=%q", svc3.host, svc3.port, svc3.NodeID())
	}

	// 关闭时 Mode=disabled
	cfg4 := testCfg()
	cfg4.Cluster.Enabled = false
	svc4 := NewService(db, cfg4, zap.NewNop(), &stubCfgSvc{}, nil)
	if svc4.Mode() != "disabled" {
		t.Fatalf("enabled=false 时 Mode 应为 disabled，实际 %q", svc4.Mode())
	}
}

func TestStartDisabledOrNoTablesIsNoop(t *testing.T) {
	// 关闭集群：不登记节点，Close 可安全调用
	svc, db, _ := newTestService(t, false)
	svc.Start(context.Background())
	svc.Close()
	var n int64
	db.Model(&model.ClusterNode{}).Count(&n)
	if n != 0 {
		t.Fatalf("关闭状态下不应登记节点，实际 %d 行", n)
	}

	// 表不存在（migration.mode=off）：跳过循环，不 panic
	cfg := testCfg()
	cfg.Runtime.InstanceID = "node-b"
	svc2 := NewService(newTestDB(t, false), cfg, zap.NewNop(), &stubCfgSvc{}, nil)
	svc2.Start(context.Background())
	svc2.Close()
}

func TestStartRegistersNodeAndStopsCleanly(t *testing.T) {
	svc, db, _ := newTestService(t, true)
	svc.Start(context.Background())
	var rec model.ClusterNode
	if err := db.First(&rec, "id = ?", "node-a").Error; err != nil {
		t.Fatalf("Start 应完成节点登记: %v", err)
	}
	if rec.Status != StatusOnline || rec.ConfigVersion != 5 || rec.Port != 9443 {
		t.Fatalf("节点登记字段错误: %+v", rec)
	}
	svc.Close()
	svc.Close() // 幂等：重复关闭不应 panic 或阻塞
}

func TestNodesHealthAndLeader(t *testing.T) {
	svc, db, _ := newTestService(t, true)
	ctx := context.Background()
	now := time.Now()
	records := []model.ClusterNode{
		// 最早启动但已离线：不能当 leader，且过期版本不标 lagging
		{ID: "old-offline", Name: "off", StartedAt: now.Add(-5 * time.Minute), LastSeen: now.Add(-2 * time.Minute), ConfigVersion: 1, Status: StatusOnline},
		// 本节点：在线且配置版本最新
		{ID: "node-a", Name: "主节点", StartedAt: now.Add(-3 * time.Minute), LastSeen: now, ConfigVersion: 5, Status: StatusOnline},
		// 在线但配置版本落后：lagging
		{ID: "node-c", Name: "落后节点", StartedAt: now.Add(-2 * time.Minute), LastSeen: now, ConfigVersion: 3, Status: StatusOnline},
	}
	for i := range records {
		if err := db.Create(&records[i]).Error; err != nil {
			t.Fatalf("写入节点失败: %v", err)
		}
	}

	nodes, err := svc.Nodes(ctx)
	if err != nil {
		t.Fatalf("读取节点失败: %v", err)
	}
	if len(nodes) != 3 {
		t.Fatalf("应返回 3 个节点，实际 %d", len(nodes))
	}
	// 按 started_at 升序
	if nodes[0].ID != "old-offline" {
		t.Fatalf("应按启动时间升序，首项为 %q", nodes[0].ID)
	}
	off, self, lag := nodes[0], nodes[1], nodes[2]
	if off.Online || off.Status != StatusOffline || off.Leader || off.Lagging {
		t.Fatalf("离线节点状态错误: %+v", off)
	}
	if !self.Online || !self.Self || !self.Leader || self.Lagging {
		t.Fatalf("本节点应为在线 leader 且不落后: %+v", self)
	}
	if !lag.Online || lag.Self || lag.Leader || !lag.Lagging {
		t.Fatalf("落后节点应在线、非 leader、lagging=true: %+v", lag)
	}
}

func TestSyncConfigReloadsOnceAndPersistsVersion(t *testing.T) {
	svc, db, stub := newTestService(t, true)
	ctx := context.Background()
	if err := db.Create(&model.ClusterNode{ID: "node-a", Name: "主节点", Status: StatusOnline}).Error; err != nil {
		t.Fatalf("写入节点失败: %v", err)
	}
	svc.lastCfg = 0
	stub.ver, stub.applied = 2, 3

	if err := svc.syncConfig(ctx); err != nil {
		t.Fatalf("同步配置失败: %v", err)
	}
	if stub.reloads != 1 || svc.lastCfg != 2 {
		t.Fatalf("应触发一次重载并记录版本: reloads=%d lastCfg=%d", stub.reloads, svc.lastCfg)
	}
	var rec model.ClusterNode
	db.First(&rec, "id = ?", "node-a")
	if rec.ConfigVersion != 2 {
		t.Fatalf("应回写节点配置版本，实际 %d", rec.ConfigVersion)
	}

	// 版本未变：不再重载
	if err := svc.syncConfig(ctx); err != nil {
		t.Fatalf("重复同步不应报错: %v", err)
	}
	if stub.reloads != 1 {
		t.Fatalf("版本未变不应重复加载，实际 %d 次", stub.reloads)
	}

	// 版本变化但重载失败：保留旧基线，下次重试
	stub.ver = 3
	stub.reloadErr = errors.New("配置表读取失败")
	if err := svc.syncConfig(ctx); err == nil {
		t.Fatal("重载失败应向上返回错误")
	}
	if svc.lastCfg != 2 || stub.reloads != 2 {
		t.Fatalf("失败后基线不应推进: lastCfg=%d reloads=%d", svc.lastCfg, stub.reloads)
	}
}

func TestDispatchValidationAndScopes(t *testing.T) {
	ctx := context.Background()

	disabled, _, _ := newTestService(t, false)
	if _, err := disabled.Dispatch(ctx, ActionRestart, nil, "all", "ops"); err == nil || !isCode(err, errs.CodeBadRequest) {
		t.Fatalf("关闭集群时应拒绝下发，实际: %v", err)
	}

	svc, db, _ := newTestService(t, true)
	if _, err := svc.Dispatch(ctx, "nuke", nil, "all", "ops"); err == nil || !isCode(err, errs.CodeBadRequest) {
		t.Fatalf("未知动作应拒绝，实际: %v", err)
	}
	if _, err := svc.Dispatch(ctx, ActionRestart, nil, "weird", "ops"); err == nil || !isCode(err, errs.CodeBadRequest) {
		t.Fatalf("非法范围应拒绝，实际: %v", err)
	}
	if _, err := svc.Dispatch(ctx, ActionRestart, nil, "all", "ops"); err == nil || !isCode(err, errs.CodeBadRequest) {
		t.Fatalf("没有节点时下发应拒绝，实际: %v", err)
	}

	now := time.Now()
	nodes := []model.ClusterNode{
		{ID: "node-a", Name: "主节点", StartedAt: now.Add(-time.Minute), LastSeen: now, Status: StatusOnline},
		{ID: "node-b", Name: "从节点", StartedAt: now, LastSeen: now, Status: StatusOnline},
		{ID: "node-off", Name: "离线节点", StartedAt: now, LastSeen: now.Add(-time.Hour), Status: StatusOnline},
	}
	for i := range nodes {
		if err := db.Create(&nodes[i]).Error; err != nil {
			t.Fatalf("写入节点失败: %v", err)
		}
	}

	// all：只选在线节点
	all, err := svc.Dispatch(ctx, ActionRestart, nil, "all", "admin")
	if err != nil {
		t.Fatalf("全部下发失败: %v", err)
	}
	if all.Total != 2 || all.Status != StatusPending || len(all.Targets) != 2 || all.Scope != "all" || all.Operator != "admin" {
		t.Fatalf("全部下发结果错误: %+v", all)
	}
	for _, tg := range all.Targets {
		if tg.NodeID == "node-off" {
			t.Fatal("all 范围不应包含离线节点")
		}
	}

	// selected（空 scope 归一化为 selected）：按指定节点下发，离线节点允许排队等上线
	sel, err := svc.Dispatch(ctx, ActionReload, []string{"node-b", "node-off"}, "", "ops")
	if err != nil {
		t.Fatalf("指定节点下发失败: %v", err)
	}
	if sel.Scope != "selected" || sel.Total != 2 || len(sel.Targets) != 2 {
		t.Fatalf("指定节点下发结果错误: %+v", sel)
	}
	var n int64
	db.Model(&model.ClusterCommandTarget{}).Where("command_id = ?", sel.ID).Count(&n)
	if n != 2 {
		t.Fatalf("应落库 2 条目标记录，实际 %d", n)
	}

	// 选中的 ID 都不存在：没有可下发节点
	if _, err := svc.Dispatch(ctx, ActionReload, []string{"ghost"}, "selected", "ops"); err == nil || !isCode(err, errs.CodeBadRequest) {
		t.Fatalf("选中不存在节点应拒绝，实际: %v", err)
	}
}

func TestExecute(t *testing.T) {
	svc, _, stub := newTestService(t, true)
	ctx := context.Background()

	if msg, err := svc.execute(ctx, model.ClusterCommand{Action: ActionRestart}); err != nil || msg == "" {
		t.Fatalf("重启指令应直接受理: msg=%q err=%v", msg, err)
	}
	stub.applied = 4
	if msg, err := svc.execute(ctx, model.ClusterCommand{Action: ActionReload}); err != nil || !strings.Contains(msg, "4") {
		t.Fatalf("重载应回报生效项数: msg=%q err=%v", msg, err)
	}
	stub.reloadErr = errors.New("boom")
	if msg, err := svc.execute(ctx, model.ClusterCommand{Action: ActionReload}); err == nil || msg != "配置加载失败" {
		t.Fatalf("重载失败应返回固定文案与错误: msg=%q err=%v", msg, err)
	}
	if _, err := svc.execute(ctx, model.ClusterCommand{Action: "unknown"}); err == nil {
		t.Fatal("未知动作应报错")
	}
}

func TestProcessOnceAndRollup(t *testing.T) {
	svc, db, stub := newTestService(t, true)
	ctx := context.Background()
	createCmd := func(action string) model.ClusterCommand {
		cmd := model.ClusterCommand{Action: action, Scope: "all", Status: StatusPending, Operator: "ops"}
		if err := db.Create(&cmd).Error; err != nil {
			t.Fatalf("写入指令失败: %v", err)
		}
		tg := model.ClusterCommandTarget{CommandID: cmd.ID, NodeID: "node-a", NodeName: "主节点", Status: StatusPending}
		if err := db.Create(&tg).Error; err != nil {
			t.Fatalf("写入目标失败: %v", err)
		}
		return cmd
	}

	// 成功路径
	okCmd := createCmd(ActionReload)
	stub.applied = 7
	if err := svc.processOnce(ctx); err != nil {
		t.Fatalf("处理指令失败: %v", err)
	}
	var tg model.ClusterCommandTarget
	db.Where("command_id = ?", okCmd.ID).First(&tg)
	if tg.Status != StatusSuccess || !strings.Contains(tg.Message, "7") {
		t.Fatalf("成功目标记录错误: %+v", tg)
	}
	var cmd model.ClusterCommand
	db.First(&cmd, "id = ?", okCmd.ID)
	if cmd.Status != StatusSuccess || cmd.Succeeded != 1 || cmd.Failed != 0 || cmd.Total != 1 {
		t.Fatalf("成功指令汇总错误: %+v", cmd)
	}

	// 失败路径
	failCmd := createCmd(ActionReload)
	stub.reloadErr = errors.New("磁盘只读")
	if err := svc.processOnce(ctx); err != nil {
		t.Fatalf("处理失败指令不应返回错误: %v", err)
	}
	tg = model.ClusterCommandTarget{}
	db.Where("command_id = ?", failCmd.ID).First(&tg)
	if tg.Status != StatusFailed || tg.Message != "配置加载失败" {
		t.Fatalf("失败目标记录错误: %+v", tg)
	}
	cmd = model.ClusterCommand{}
	db.First(&cmd, "id = ?", failCmd.ID)
	if cmd.Status != StatusFailed || cmd.Failed != 1 || cmd.Succeeded != 0 {
		t.Fatalf("失败指令汇总错误: %+v", cmd)
	}

	// 汇总状态：部分成功为 partial，仍有待执行为 running
	partial := model.ClusterCommand{Action: ActionReload, Status: StatusPending}
	if err := db.Create(&partial).Error; err != nil {
		t.Fatalf("写入指令失败: %v", err)
	}
	now := time.Now()
	for _, s := range []struct {
		status string
		done   bool
	}{{StatusSuccess, true}, {StatusFailed, true}} {
		tgt := model.ClusterCommandTarget{CommandID: partial.ID, NodeID: "node-a", Status: s.status}
		if s.done {
			tgt.FinishedAt = &now
		}
		if err := db.Create(&tgt).Error; err != nil {
			t.Fatalf("写入目标失败: %v", err)
		}
	}
	svc.rollup(ctx, partial.ID)
	cmd = model.ClusterCommand{}
	db.First(&cmd, "id = ?", partial.ID)
	if cmd.Status != StatusPartial || cmd.Succeeded != 1 || cmd.Failed != 1 || cmd.Total != 2 {
		t.Fatalf("部分成功汇总错误: %+v", cmd)
	}
}

func TestCleanupAndCommands(t *testing.T) {
	svc, db, _ := newTestService(t, true)
	ctx := context.Background()

	oldCmd := model.ClusterCommand{Action: ActionRestart, Status: StatusSuccess}
	recentCmd := model.ClusterCommand{Action: ActionReload, Status: StatusSuccess}
	for _, c := range []*model.ClusterCommand{&oldCmd, &recentCmd} {
		if err := db.Create(c).Error; err != nil {
			t.Fatalf("写入指令失败: %v", err)
		}
		if err := db.Create(&model.ClusterCommandTarget{CommandID: c.ID, NodeID: "n1", Status: StatusSuccess}).Error; err != nil {
			t.Fatalf("写入目标失败: %v", err)
		}
	}
	if err := db.Model(&model.ClusterCommand{}).Where("id = ?", oldCmd.ID).
		UpdateColumn("created_at", time.Now().AddDate(0, 0, -40)).Error; err != nil {
		t.Fatalf("回填时间失败: %v", err)
	}

	n, err := svc.Cleanup(ctx, 30)
	if err != nil || n != 1 {
		t.Fatalf("应清理 1 条过期指令: n=%d err=%v", n, err)
	}
	var cnt int64
	db.Model(&model.ClusterCommand{}).Where("id = ?", oldCmd.ID).Count(&cnt)
	if cnt != 0 {
		t.Fatalf("过期指令应被删除，剩余 %d", cnt)
	}
	db.Model(&model.ClusterCommandTarget{}).Where("command_id = ?", oldCmd.ID).Count(&cnt)
	if cnt != 0 {
		t.Fatalf("过期指令的目标也应一并删除，剩余 %d", cnt)
	}
	// days<=0 按默认 30 天；此时没有更新过期指令
	if n, err := svc.Cleanup(ctx, 0); err != nil || n != 0 {
		t.Fatalf("无过期数据时应返回 0: n=%d err=%v", n, err)
	}

	list, err := svc.Commands(ctx, 0)
	if err != nil || len(list) != 1 {
		t.Fatalf("Commands 应返回剩余 1 条指令: len=%d err=%v", len(list), err)
	}
	if list[0].ID != recentCmd.ID || len(list[0].Targets) != 1 {
		t.Fatalf("指令列表内容错误: %+v", list[0])
	}
}

func TestHandlers(t *testing.T) {
	svc, _, _ := newTestService(t, true)
	h := NewHandler(svc)

	w, env := apitest.Call(t, h.Nodes, http.MethodGet, "/ops/cluster/nodes", "", nil)
	apitest.Expect(t, w, env, http.StatusOK)
	var out struct {
		Mode   string     `json:"mode"`
		NodeID string     `json:"nodeId"`
		Nodes  []NodeView `json:"nodes"`
	}
	apitest.Decode(t, env, &out)
	if out.Mode != "cluster" || out.NodeID != "node-a" {
		t.Fatalf("节点接口响应错误: %+v", out)
	}

	w, env = apitest.Call(t, h.Commands, http.MethodGet, "/ops/cluster/commands", "", nil)
	apitest.Expect(t, w, env, http.StatusOK)

	// 缺 action：参数绑定即失败，进不到业务层
	w, env = apitest.Call(t, h.Dispatch, http.MethodPost, "/ops/cluster/dispatch", `{"scope":"all"}`, nil)
	apitest.Expect(t, w, env, http.StatusBadRequest)

	// 没有节点可下发：业务错误同样返回 400
	w, env = apitest.Call(t, h.Dispatch, http.MethodPost, "/ops/cluster/dispatch", `{"action":"restart","scope":"all"}`, nil)
	apitest.Expect(t, w, env, http.StatusBadRequest)
}

func isCode(err error, code int) bool {
	var e *errs.Error
	return errors.As(err, &e) && e.Code == code
}

// TestCheckSQLiteSingleNode SQLite 下检测到其它活跃节点应拒绝启动；
// 过期节点或 MySQL 驱动不受影响，避免单机重启被历史节点记录误伤。
func TestCheckSQLiteSingleNode(t *testing.T) {
	db := newTestDB(t, true)
	cfg := testCfg()
	cfg.DB.Driver = "sqlite"
	cfg.Runtime.InstanceID = "node-b"
	svc := NewService(db, cfg, zap.NewNop(), &stubCfgSvc{}, nil)

	if err := svc.CheckSQLiteSingle(context.Background()); err != nil {
		t.Fatalf("空表时不应拦截: %v", err)
	}
	now := time.Now()
	if err := db.Create(&model.ClusterNode{ID: "node-a", Name: "a", Host: "10.0.0.1", Port: 9000,
		Status: StatusOnline, StartedAt: now, LastSeen: now}).Error; err != nil {
		t.Fatal(err)
	}
	err := svc.CheckSQLiteSingle(context.Background())
	if err == nil || !strings.Contains(err.Error(), "node-a") || !strings.Contains(err.Error(), "MySQL") {
		t.Fatalf("存在活跃节点时应给出可操作报错，实际: %v", err)
	}
	// 节点下线超过两倍离线阈值后不再视为“同时在线”，重启本机应放行
	if err := db.Model(&model.ClusterNode{}).Where("id = ?", "node-a").
		Update("last_seen", now.Add(-3*time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	if err := svc.CheckSQLiteSingle(context.Background()); err != nil {
		t.Fatalf("过期节点不应阻塞启动: %v", err)
	}
	// 换 MySQL 后即使有活跃节点也放行
	cfg.DB.Driver = "mysql"
	if err := svc.CheckSQLiteSingle(context.Background()); err != nil {
		t.Fatalf("非 SQLite 驱动不应拦截: %v", err)
	}
}
