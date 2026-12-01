package system

import (
	"context"
	"path/filepath"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/glebarez/sqlite"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/pkg/query"
)

// newEnvService 建一个只装了环境表的临时库。
func newEnvService(t *testing.T, env string) (*EnvironmentService, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "env.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	if err := db.AutoMigrate(&model.SysEnvironment{}); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	cfg := &config.Config{App: config.App{Name: "测试控制台", Env: env, Version: "1.2.3"}}
	return NewEnvironmentService(db, cfg), db
}

func TestEnsureCurrentCreatesWithDefaults(t *testing.T) {
	svc, db := newEnvService(t, "prod")
	ctx := context.Background()

	if err := svc.EnsureCurrent(ctx); err != nil {
		t.Fatalf("EnsureCurrent: %v", err)
	}
	var row model.SysEnvironment
	if err := db.First(&row).Error; err != nil {
		t.Fatalf("查询: %v", err)
	}
	if row.Name != "生产环境" || row.Color != "#f04438" || !row.Current {
		t.Fatalf("默认值不符合预期: %+v", row)
	}
	if row.Status != model.StatusEnabled {
		t.Fatalf("新记录应为启用状态: %d", row.Status)
	}
	// 没在配置里声明过的本环境属于页面可编辑的那类，来源是 ui。
	if row.Source != model.EnvSourceUI {
		t.Fatalf("自动补出的本环境来源应为 ui，实际 %q", row.Source)
	}

	// 幂等：再跑一次不应新增记录。
	if err := svc.EnsureCurrent(ctx); err != nil {
		t.Fatalf("第二次 EnsureCurrent: %v", err)
	}
	var n int64
	db.Model(&model.SysEnvironment{}).Count(&n)
	if n != 1 {
		t.Fatalf("应只有一条记录，实际 %d", n)
	}
}

func TestEnsureCurrentKeepsCustomNameAndColor(t *testing.T) {
	svc, db := newEnvService(t, "prod")
	ctx := context.Background()
	// 管理员改过名称与配色后，重启不能被默认值覆盖。
	db.Create(&model.SysEnvironment{Name: "线上主站", Env: "prod", Color: "#123456", Status: 1})

	if err := svc.EnsureCurrent(ctx); err != nil {
		t.Fatalf("EnsureCurrent: %v", err)
	}
	var row model.SysEnvironment
	db.First(&row, "env = ?", "prod")
	if row.Name != "线上主站" || row.Color != "#123456" || !row.Current {
		t.Fatalf("自定义展示信息被覆盖: %+v", row)
	}
}

func TestEnsureCurrentConvergesSingleCurrent(t *testing.T) {
	svc, db := newEnvService(t, "test")
	ctx := context.Background()
	// 历史脏数据：两条都标了 current。
	db.Create(&model.SysEnvironment{Name: "开发环境", Env: "dev", Current: true, Status: 1})
	db.Create(&model.SysEnvironment{Name: "测试环境", Env: "test", Current: true, Status: 1})

	if err := svc.EnsureCurrent(ctx); err != nil {
		t.Fatalf("EnsureCurrent: %v", err)
	}
	var rows []model.SysEnvironment
	db.Order("env").Find(&rows)
	if len(rows) != 2 {
		t.Fatalf("记录数应为 2，实际 %d", len(rows))
	}
	for _, r := range rows {
		if want := r.Env == "test"; r.Current != want {
			t.Fatalf("current 收敛错误: %s current=%v", r.Env, r.Current)
		}
	}
}

func TestBuildEnvURL(t *testing.T) {
	cases := []struct {
		scheme, host string
		port         int
		want         string
	}{
		{"http", "127.0.0.1", 9020, "http://127.0.0.1:9020"},
		{"https", "admin.example.com", 443, "https://admin.example.com"},
		{"http", "10.0.0.5", 80, "http://10.0.0.5"},
		{"", "10.0.0.5", 9000, "http://10.0.0.5:9000"},
		{"https", "10.0.0.5", 0, "https://10.0.0.5"},
		{"http", "", 9000, ""},
	}
	for _, c := range cases {
		if got := BuildEnvURL(c.scheme, c.host, c.port); got != c.want {
			t.Errorf("BuildEnvURL(%q,%q,%d) = %q，期望 %q", c.scheme, c.host, c.port, got, c.want)
		}
	}
}

func TestCreateNormalizesAddress(t *testing.T) {
	svc, _ := newEnvService(t, "dev")
	ctx := context.Background()
	if err := svc.EnsureCurrent(ctx); err != nil {
		t.Fatalf("EnsureCurrent: %v", err)
	}

	// 管理员把完整 URL 粘进地址框是常见操作，应被拆成 scheme/host/port，
	// 而不是拼出 http://http://...
	v, err := svc.Create(ctx, &EnvironmentInput{Name: "生产环境", Env: "PROD", Host: "https://10.1.2.3:9020"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if v.Env != "prod" {
		t.Fatalf("环境标识应转小写，实际 %q", v.Env)
	}
	if v.Scheme != "https" || v.Host != "10.1.2.3" || v.Port != 9020 {
		t.Fatalf("地址拆分错误: %+v", v)
	}
	if v.URL != "https://10.1.2.3:9020" {
		t.Fatalf("跳转地址错误: %s", v.URL)
	}
}

func TestCreateValidation(t *testing.T) {
	svc, _ := newEnvService(t, "dev")
	ctx := context.Background()
	if err := svc.EnsureCurrent(ctx); err != nil {
		t.Fatalf("EnsureCurrent: %v", err)
	}

	bad := []EnvironmentInput{
		{Name: "", Env: "test"},                         // 名称必填
		{Name: "测试", Env: "1test"},                      // 数字开头
		{Name: "测试", Env: "test", Color: "red"},         // 颜色不是 #RRGGBB
		{Name: "测试", Env: "test", Host: "10.0.0.1/api"}, // 地址带路径
		{Name: "重复", Env: "dev"},                        // 标识重复
	}
	for i, in := range bad {
		c := in
		if _, err := svc.Create(ctx, &c); err == nil {
			t.Fatalf("第 %d 个非法入参未被拒绝: %+v", i, in)
		}
	}
}

func TestDeleteCurrentRejected(t *testing.T) {
	svc, db := newEnvService(t, "prod")
	ctx := context.Background()
	if err := svc.EnsureCurrent(ctx); err != nil {
		t.Fatalf("EnsureCurrent: %v", err)
	}
	var row model.SysEnvironment
	db.First(&row, "env = ?", "prod")
	if err := svc.Delete(ctx, row.ID); err == nil {
		t.Fatal("本环境不应允许删除")
	}

	other, err := svc.Create(ctx, &EnvironmentInput{Name: "开发环境", Env: "dev", Host: "127.0.0.1", Port: 9000})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := svc.Delete(ctx, other.ID); err != nil {
		t.Fatalf("删除普通环境失败: %v", err)
	}
}

func TestSwitchableSkipsDisabledAndOrdersCurrentFirst(t *testing.T) {
	svc, db := newEnvService(t, "test")
	ctx := context.Background()
	if err := svc.EnsureCurrent(ctx); err != nil {
		t.Fatalf("EnsureCurrent: %v", err)
	}
	db.Create(&model.SysEnvironment{Name: "生产环境", Env: "prod", Host: "10.0.0.1", Port: 9020, Sort: 0, Status: 1})
	db.Create(&model.SysEnvironment{Name: "已下线", Env: "old", Host: "10.0.0.9", Port: 9020, Status: 0})

	list, err := svc.Switchable(ctx)
	if err != nil {
		t.Fatalf("Switchable: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("应只返回 2 条启用环境，实际 %d", len(list))
	}
	if !list[0].Current || list[0].Env != "test" {
		t.Fatalf("本环境应排在最前: %+v", list[0])
	}
	if list[1].URL != "http://10.0.0.1:9020" {
		t.Fatalf("跳转地址错误: %s", list[1].URL)
	}
}

func TestPublicFallsBackToDefaults(t *testing.T) {
	svc, _ := newEnvService(t, "staging")
	got, err := svc.Public(context.Background())
	if err != nil {
		t.Fatalf("Public: %v", err)
	}
	// 尚未建记录时也要能回答（登录页在装配前就可能被打开）。
	if got.Name != "预发布环境" || got.Color != "#f79009" {
		t.Fatalf("未知标识的默认值不符: %+v", got)
	}
	if got.SiteName != "测试控制台" || got.Version != "1.2.3" {
		t.Fatalf("站点信息未透传: %+v", got)
	}
}

func TestListPaginationAndSearch(t *testing.T) {
	svc, db := newEnvService(t, "dev")
	ctx := context.Background()
	if err := svc.EnsureCurrent(ctx); err != nil {
		t.Fatalf("EnsureCurrent: %v", err)
	}
	db.Create(&model.SysEnvironment{Name: "生产环境", Env: "prod", Host: "10.0.0.1", Status: 1})
	db.Create(&model.SysEnvironment{Name: "压测环境", Env: "bench", Host: "10.0.0.2", Status: 1})

	p := &query.Params{Page: 1, PageSize: 10}
	p.Keyword = "生产"
	list, total, err := svc.List(ctx, p)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if total != 1 || len(list) != 1 || list[0].Env != "prod" {
		t.Fatalf("搜索未命中: total=%d list=%+v", total, list)
	}
}

/* ------------------------------------------------- 配置文件声明的环境清单 */

// newEnvServiceWith 建库并带上配置里声明的环境清单。
func newEnvServiceWith(t *testing.T, env string, declared []config.AppEnvironment) (*EnvironmentService, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "env.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	if err := db.AutoMigrate(&model.SysEnvironment{}); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	cfg := &config.Config{App: config.App{
		Name: "测试控制台", Env: env, Version: "1.2.3", Environments: declared,
	}}
	return NewEnvironmentService(db, cfg), db
}

func TestSyncDeclaredCreatesFromConfig(t *testing.T) {
	svc, db := newEnvServiceWith(t, "dev", []config.AppEnvironment{
		{Env: "dev", Name: "本地开发", Scheme: "http", Host: "127.0.0.1", Port: 9020, Color: "#12b76a"},
		{Env: "prod", Name: "生产环境", Scheme: "https", Host: "ops.example.com", Port: 443, Sort: 2},
	})
	ctx := context.Background()
	if err := svc.SyncDeclared(ctx); err != nil {
		t.Fatalf("SyncDeclared: %v", err)
	}
	if err := svc.EnsureCurrent(ctx); err != nil {
		t.Fatalf("EnsureCurrent: %v", err)
	}

	var rows []model.SysEnvironment
	db.Order("env").Find(&rows)
	if len(rows) != 2 {
		t.Fatalf("应建出 2 条环境，实际 %d", len(rows))
	}
	for _, r := range rows {
		if r.Source != model.EnvSourceConfig {
			t.Fatalf("%s 的来源应为 config，实际 %q", r.Env, r.Source)
		}
	}
	var dev model.SysEnvironment
	db.First(&dev, "env = ?", "dev")
	if !dev.Current || dev.Name != "本地开发" || dev.Color != "#12b76a" || dev.Port != 9020 {
		t.Fatalf("配置声明的本环境未按声明落库: %+v", dev)
	}
	var prod model.SysEnvironment
	db.First(&prod, "env = ?", "prod")
	// 配置没写配色时按标识给默认值，而不是留空。
	if prod.Color != "#f04438" || prod.Scheme != "https" || prod.Sort != 2 {
		t.Fatalf("默认配色或声明字段丢失: %+v", prod)
	}
}

func TestSyncDeclaredKeepsOperatorFields(t *testing.T) {
	svc, db := newEnvServiceWith(t, "dev", []config.AppEnvironment{
		{Env: "prod", Name: "生产环境", Scheme: "http", Host: "10.0.0.1", Port: 9000},
	})
	ctx := context.Background()
	// 先跑一次建出记录，再模拟管理员改名称、配色，以及地址被配置挪走。
	if err := svc.SyncDeclared(ctx); err != nil {
		t.Fatalf("首次 SyncDeclared: %v", err)
	}
	db.Model(&model.SysEnvironment{}).Where("env = ?", "prod").
		Updates(map[string]any{"name": "线上主站", "color": "#123456", "sort": 7})

	svc.cfg.App.Environments[0].Host = "10.0.0.2"
	svc.cfg.App.Environments[0].Port = 9443
	if err := svc.SyncDeclared(ctx); err != nil {
		t.Fatalf("再次 SyncDeclared: %v", err)
	}

	var row model.SysEnvironment
	db.First(&row, "env = ?", "prod")
	if row.Name != "线上主站" || row.Color != "#123456" || row.Sort != 7 {
		t.Fatalf("运营字段被配置覆盖: %+v", row)
	}
	if row.Host != "10.0.0.2" || row.Port != 9443 {
		t.Fatalf("地址未按配置对齐: %+v", row)
	}
}

func TestSyncDeclaredDemotesRemoved(t *testing.T) {
	declared := []config.AppEnvironment{
		{Env: "dev", Name: "开发环境", Host: "127.0.0.1", Port: 9020},
		{Env: "old", Name: "旧环境", Host: "10.0.0.9", Port: 9020},
	}
	svc, db := newEnvServiceWith(t, "dev", declared)
	ctx := context.Background()
	if err := svc.SyncDeclared(ctx); err != nil {
		t.Fatalf("SyncDeclared: %v", err)
	}

	// 从配置里去掉 old：记录留着，来源降回 ui，管理员可以删。
	svc.cfg.App.Environments = declared[:1]
	if err := svc.SyncDeclared(ctx); err != nil {
		t.Fatalf("第二次 SyncDeclared: %v", err)
	}
	var old model.SysEnvironment
	if err := db.First(&old, "env = ?", "old").Error; err != nil {
		t.Fatalf("配置移除后记录不应被删: %v", err)
	}
	if old.Source != model.EnvSourceUI {
		t.Fatalf("应降回 ui 来源，实际 %q", old.Source)
	}
	if err := svc.Delete(ctx, old.ID); err != nil {
		t.Fatalf("降回 ui 后应可删除: %v", err)
	}
}

func TestDeclaredEnvIsReadOnlyForAddress(t *testing.T) {
	svc, _ := newEnvServiceWith(t, "dev", []config.AppEnvironment{
		{Env: "prod", Name: "生产环境", Scheme: "https", Host: "ops.example.com", Port: 443},
	})
	ctx := context.Background()
	if err := svc.SyncDeclared(ctx); err != nil {
		t.Fatalf("SyncDeclared: %v", err)
	}
	v, err := svc.Create(ctx, &EnvironmentInput{Name: "临时", Env: "tmp"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	list, _, err := svc.List(ctx, &query.Params{Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	var prodID string
	for _, it := range list {
		if it.Env == "prod" {
			prodID = it.ID
		}
	}
	if prodID == "" {
		t.Fatal("未找到配置声明的 prod 条目")
	}

	// 改地址：拒绝，并说清楚该改哪里。
	if err := svc.Update(ctx, prodID, &EnvironmentInput{
		Name: "生产环境", Env: "prod", Scheme: "http", Host: "10.0.0.1", Port: 9000,
	}); err == nil {
		t.Fatal("配置声明的地址不应允许页面修改")
	}
	// 改名称与配色：允许，这是运营字段。
	if err := svc.Update(ctx, prodID, &EnvironmentInput{
		Name: "线上主站", Env: "prod", Scheme: "https", Host: "ops.example.com", Port: 443, Color: "#f04438",
	}); err != nil {
		t.Fatalf("运营字段应允许修改: %v", err)
	}
	var row model.SysEnvironment
	svc.db.First(&row, "id = ?", prodID)
	if row.Name != "线上主站" || row.Color != "#f04438" {
		t.Fatalf("运营字段未保存: %+v", row)
	}
	// 删除：拒绝。
	if err := svc.Delete(ctx, prodID); err == nil {
		t.Fatal("配置声明的条目不应允许删除")
	}
	// 手工条目仍可删除。
	if err := svc.Delete(ctx, v.ID); err != nil {
		t.Fatalf("手工条目应可删除: %v", err)
	}
}
