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
	if err := db.AutoMigrate(&model.SysEnvironment{}, &model.SysConfig{}); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	cfg := &config.Config{
		App:    config.App{Name: "测试控制台", Env: env, Version: "1.2.3"},
		Server: config.Server{Host: "0.0.0.0", Port: 9021},
	}
	// 本机地址探测与本机网卡解耦：固定"探测到 192.168.1.10"，断言才稳定。
	localIP = func() string { return "192.168.1.10" }
	localIPs = func() []string { return []string{"192.168.1.10", "10.8.0.2"} }
	t.Cleanup(func() {
		localIP = detectLocalIP
		localIPs = detectLocalIPs
	})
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
	// 地址是启动时探测出来的：来源 auto，端口取 server.port，协议取 tls 配置。
	if row.Source != model.EnvSourceAuto {
		t.Fatalf("自动补出的本环境来源应为 auto，实际 %q", row.Source)
	}
	if row.Host != "192.168.1.10" || row.Port != 9021 || row.Scheme != "http" {
		t.Fatalf("本环境地址未按部署事实落地: %+v", row)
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
	svc.cfg.App.Icon = "/uploads/brand/icon.png"
	got, err := svc.Public(context.Background())
	if err != nil {
		t.Fatalf("Public: %v", err)
	}
	// 尚未建记录时也要能回答（登录页在装配前就可能被打开）。
	if got.Name != "预发布环境" || got.Color != "#f79009" {
		t.Fatalf("未知标识的默认值不符: %+v", got)
	}
	if got.SiteName != "测试控制台" || got.Icon != "/uploads/brand/icon.png" || got.Version != "1.2.3" {
		t.Fatalf("站点信息未透传: %+v", got)
	}
}

func TestPublicPrefersSiteNameParameter(t *testing.T) {
	svc, db := newEnvService(t, "test")
	ctx := context.Background()
	// 参数配置里的 site.name 是标题/品牌名的权威来源，优先于配置文件的 app.name。
	if err := db.Create(&model.SysConfig{Key: "site.name", Value: "  Keel 企业管理平台  ", Name: "站点名称", Group: "basic", Public: true, Type: "string"}).Error; err != nil {
		t.Fatalf("写入站点名称参数失败: %v", err)
	}
	got, err := svc.Public(ctx)
	if err != nil {
		t.Fatalf("Public: %v", err)
	}
	if got.SiteName != "Keel 企业管理平台" {
		t.Fatalf("应优先读取 site.name，实际 %q", got.SiteName)
	}
	// 改参数后立即反映，无需重启。
	if err := db.Model(&model.SysConfig{}).Where("config_key = ?", "site.name").Update("value", "新的平台名").Error; err != nil {
		t.Fatalf("更新参数失败: %v", err)
	}
	got, err = svc.Public(ctx)
	if err != nil || got.SiteName != "新的平台名" {
		t.Fatalf("更新 site.name 后应即时生效: %+v %v", got, err)
	}
	// 空值回落 app.name（避免清空参数后标题变空）。
	if err := db.Model(&model.SysConfig{}).Where("config_key = ?", "site.name").Update("value", "   ").Error; err != nil {
		t.Fatalf("清空参数失败: %v", err)
	}
	got, err = svc.Public(ctx)
	if err != nil || got.SiteName != "测试控制台" {
		t.Fatalf("空 site.name 应回落 app.name: %+v %v", got, err)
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

/* ----------------------------------------------------- 本环境地址来自部署事实 */

// 本环境的协议与端口以 server 为准，与页面填什么无关。
func TestEnsureCurrentSyncsServerEndpoint(t *testing.T) {
	svc, db := newEnvService(t, "dev")
	ctx := context.Background()
	if err := svc.EnsureCurrent(ctx); err != nil {
		t.Fatalf("EnsureCurrent: %v", err)
	}
	// 模拟改了 server.port、启用了 TLS：重启后端口与协议要跟着走。
	svc.cfg.Server.Port = 9443
	svc.cfg.Server.TLSCert = "cert.pem"
	svc.cfg.Server.TLSKey = "key.pem"
	if err := svc.EnsureCurrent(ctx); err != nil {
		t.Fatalf("第二次 EnsureCurrent: %v", err)
	}
	var row model.SysEnvironment
	db.First(&row, "env = ?", "dev")
	if row.Port != 9443 || row.Scheme != "https" {
		t.Fatalf("端口/协议未对齐 server: %+v", row)
	}
}

// 探测出来的地址跟着机器走；一旦管理员手填过，就不再自动覆盖。
func TestEnsureCurrentFollowsAutoHostUntilManualEdit(t *testing.T) {
	svc, db := newEnvService(t, "dev")
	ctx := context.Background()
	if err := svc.EnsureCurrent(ctx); err != nil {
		t.Fatalf("EnsureCurrent: %v", err)
	}

	// 换网段：探测结果变了，auto 条目应自动跟进。
	localIP = func() string { return "192.168.3.20" }
	if err := svc.EnsureCurrent(ctx); err != nil {
		t.Fatalf("换网段后 EnsureCurrent: %v", err)
	}
	var row model.SysEnvironment
	db.First(&row, "env = ?", "dev")
	if row.Host != "192.168.3.20" || row.Source != model.EnvSourceAuto {
		t.Fatalf("auto 条目未跟随探测结果: %+v", row)
	}

	// 管理员改成域名：来源转 ui，之后探测结果不再覆盖它。
	if err := svc.Update(ctx, row.ID, &EnvironmentInput{
		Name: row.Name, Env: row.Env, Scheme: row.Scheme, Host: "console.example.com", Port: row.Port,
	}); err != nil {
		t.Fatalf("改主机名: %v", err)
	}
	localIP = func() string { return "10.9.9.9" }
	if err := svc.EnsureCurrent(ctx); err != nil {
		t.Fatalf("手改后 EnsureCurrent: %v", err)
	}
	db.First(&row, "env = ?", "dev")
	if row.Host != "console.example.com" || row.Source != model.EnvSourceUI {
		t.Fatalf("手填的主机名被自动探测覆盖: %+v", row)
	}
}

func TestUpdateLocksOwnEndpoint(t *testing.T) {
	svc, _ := newEnvService(t, "dev")
	ctx := context.Background()
	if err := svc.EnsureCurrent(ctx); err != nil {
		t.Fatalf("EnsureCurrent: %v", err)
	}
	row, err := svc.Public(ctx)
	if err != nil {
		t.Fatalf("Public: %v", err)
	}
	var cur model.SysEnvironment
	svc.db.First(&cur, "env = ?", row.Env)

	base := EnvironmentInput{Name: cur.Name, Env: cur.Env, Scheme: cur.Scheme, Host: cur.Host, Port: cur.Port}
	bad := []EnvironmentInput{
		{Name: cur.Name, Env: cur.Env, Scheme: cur.Scheme, Host: cur.Host, Port: cur.Port + 1}, // 端口归 server
		{Name: cur.Name, Env: cur.Env, Scheme: "https", Host: cur.Host, Port: cur.Port},        // 协议归 tls
		{Name: cur.Name, Env: "other", Scheme: cur.Scheme, Host: cur.Host, Port: cur.Port},     // 标识归 app.env
	}
	for i, in := range bad {
		c := in
		if err := svc.Update(ctx, cur.ID, &c); err == nil {
			t.Fatalf("第 %d 项应被拒绝: %+v", i, in)
		}
	}
	// 主机名与运营字段可以改。
	base.Host = "198.51.100.7"
	base.Name = "本机"
	if err := svc.Update(ctx, cur.ID, &base); err != nil {
		t.Fatalf("主机名应可改: %v", err)
	}
}

func TestUpdateOtherEnvAllowsAddress(t *testing.T) {
	svc, _ := newEnvService(t, "dev")
	ctx := context.Background()
	if err := svc.EnsureCurrent(ctx); err != nil {
		t.Fatalf("EnsureCurrent: %v", err)
	}
	v, err := svc.Create(ctx, &EnvironmentInput{Name: "测试环境", Env: "test", Host: "10.0.0.7", Port: 9000})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := svc.Update(ctx, v.ID, &EnvironmentInput{
		Name: "测试环境", Env: "test", Scheme: "https", Host: "test.example.com", Port: 443,
	}); err != nil {
		t.Fatalf("非本环境地址应可改: %v", err)
	}
	var row model.SysEnvironment
	svc.db.First(&row, "id = ?", v.ID)
	if row.Scheme != "https" || row.Host != "test.example.com" || row.Port != 443 {
		t.Fatalf("地址未保存: %+v", row)
	}
}

// 删掉的非本环境不会被启动流程复活。
func TestDeletedNonCurrentEnvStaysDeleted(t *testing.T) {
	svc, db := newEnvService(t, "dev")
	ctx := context.Background()
	if err := svc.EnsureCurrent(ctx); err != nil {
		t.Fatalf("EnsureCurrent: %v", err)
	}
	v, err := svc.Create(ctx, &EnvironmentInput{Name: "测试环境", Env: "test", Host: "10.0.0.7"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := svc.Delete(ctx, v.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := svc.EnsureCurrent(ctx); err != nil {
			t.Fatalf("第 %d 次 EnsureCurrent: %v", i+1, err)
		}
	}
	list, _, err := svc.List(ctx, &query.Params{Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for _, it := range list {
		if it.Env == "test" {
			t.Fatal("删除后的环境被启动流程复活了")
		}
	}
	var tomb model.SysEnvironment
	if err := db.Unscoped().First(&tomb, "env = ?", "test").Error; err != nil {
		t.Fatalf("墓碑记录应保留: %v", err)
	}
	if !tomb.DeletedAt.Valid {
		t.Fatal("软删除标记被抹掉了")
	}
}

// 删掉再按同标识新增视为恢复：软删除记录占着唯一索引，不能插第二条。
func TestRecreateRestoresDeletedEnv(t *testing.T) {
	svc, db := newEnvService(t, "dev")
	ctx := context.Background()
	if err := svc.EnsureCurrent(ctx); err != nil {
		t.Fatalf("EnsureCurrent: %v", err)
	}
	first, err := svc.Create(ctx, &EnvironmentInput{Name: "测试环境", Env: "test", Host: "10.0.0.7", Port: 9000})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := svc.Delete(ctx, first.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	again, err := svc.Create(ctx, &EnvironmentInput{Name: "测试环境二号", Env: "test", Host: "10.0.0.8", Port: 9001})
	if err != nil {
		t.Fatalf("同标识再新增应恢复而不是失败: %v", err)
	}
	if again.ID != first.ID {
		t.Fatalf("恢复应复用原记录，ID %s → %s", first.ID, again.ID)
	}
	if again.Name != "测试环境二号" || again.URL != "http://10.0.0.8:9001" {
		t.Fatalf("恢复后未按新入参更新: %+v", again)
	}
	var n int64
	db.Model(&model.SysEnvironment{}).Where("env = ?", "test").Count(&n)
	if n != 1 {
		t.Fatalf("同标识只应有一条有效记录，实际 %d", n)
	}
}

// app.env 换到一套曾被删掉的环境时，本环境必须重新出现，而不是撞唯一索引。
func TestEnsureCurrentRestoresSoftDeletedSelf(t *testing.T) {
	svc, db := newEnvService(t, "dev")
	ctx := context.Background()
	if err := svc.EnsureCurrent(ctx); err != nil {
		t.Fatalf("EnsureCurrent: %v", err)
	}
	other, err := svc.Create(ctx, &EnvironmentInput{Name: "测试环境", Env: "test", Host: "10.0.0.7"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := svc.Delete(ctx, other.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	svc.cfg.App.Env = "test"
	if err := svc.EnsureCurrent(ctx); err != nil {
		t.Fatalf("切换后 EnsureCurrent: %v", err)
	}
	var row model.SysEnvironment
	if err := db.First(&row, "env = ?", "test").Error; err != nil {
		t.Fatalf("本环境记录未恢复: %v", err)
	}
	if !row.Current {
		t.Fatal("恢复后的记录应被标记为本环境")
	}
}

// 新建条目若正是本环境，协议与端口仍以 server 为准。
func TestCreateOwnEnvUsesServerEndpoint(t *testing.T) {
	svc, _ := newEnvService(t, "dev")
	ctx := context.Background()
	v, err := svc.Create(ctx, &EnvironmentInput{
		Name: "开发环境", Env: "dev", Scheme: "https", Host: "127.0.0.1", Port: 1234,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if v.Port != 9021 || v.Scheme != "http" {
		t.Fatalf("本环境的协议/端口应取 server，实际 %+v", v)
	}
}

// 直连部署：协议与端口锁死；有前置网关（trust_proxy）时允许改成对外入口。
func TestAddressLockedOnlyWithoutGateway(t *testing.T) {
	svc, _ := newEnvService(t, "dev")
	ctx := context.Background()
	if err := svc.EnsureCurrent(ctx); err != nil {
		t.Fatalf("EnsureCurrent: %v", err)
	}
	list, _, err := svc.List(ctx, &query.Params{Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	var self EnvironmentView
	for _, it := range list {
		if it.Current {
			self = it
		}
	}
	if !self.AddressLocked {
		t.Fatal("直连部署下本环境的地址应锁定")
	}

	// 开启前置网关：对外入口与进程监听不是一回事，允许页面覆盖。
	svc.cfg.Server.TrustProxy = true
	list, _, err = svc.List(ctx, &query.Params{Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for _, it := range list {
		if it.Current && it.AddressLocked {
			t.Fatal("有网关时地址不应锁定")
		}
	}
	if err := svc.Update(ctx, self.ID, &EnvironmentInput{
		Name: self.Name, Env: self.Env, Scheme: "https", Host: "console.example.com", Port: 443,
	}); err != nil {
		t.Fatalf("有网关时应允许改对外入口: %v", err)
	}
	// 重启不能被 server.port 打回。
	if err := svc.EnsureCurrent(ctx); err != nil {
		t.Fatalf("EnsureCurrent: %v", err)
	}
	var row model.SysEnvironment
	svc.db.First(&row, "id = ?", self.ID)
	if row.Port != 443 || row.Scheme != "https" || row.Host != "console.example.com" {
		t.Fatalf("有网关时对外入口被覆盖: %+v", row)
	}
}
