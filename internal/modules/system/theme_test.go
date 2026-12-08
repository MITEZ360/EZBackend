package system

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/glebarez/sqlite"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/cache"
	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/internal/platform/uipref"
)

// newThemeService 建一个只装了参数表的临时库。
func newThemeService(t *testing.T) (*ConfigService, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "theme.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	if err := db.AutoMigrate(&model.SysConfig{}); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	ch, err := cache.New(config.Redis{}, zap.NewNop())
	if err != nil {
		t.Fatalf("建缓存失败: %v", err)
	}
	return NewConfigService(db, ch, &config.Config{}), db
}

// TestDefaultThemeLifecycle 系统默认外观：未配置为空 → 保存后公开可读 → 清除后回到空。
func TestDefaultThemeLifecycle(t *testing.T) {
	svc, db := newThemeService(t)
	ctx := context.Background()

	got, err := svc.DefaultTheme(ctx)
	if err != nil || got != "" {
		t.Fatalf("初始应为空，得到 %q err=%v", got, err)
	}
	// 公开配置此时不应包含主题键
	pub, err := svc.Public(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := pub[uipref.Key]; ok {
		t.Fatal("未配置时公开配置里不该有主题")
	}

	saved, err := svc.SetDefaultTheme(ctx, `{"color":"#CA8A04","menu":"brand","dark":true}`)
	if err != nil {
		t.Fatalf("保存失败: %v", err)
	}
	if !strings.Contains(saved, `"#ca8a04"`) || !strings.Contains(saved, `"menu":"brand"`) {
		t.Fatalf("保存值未规范化: %s", saved)
	}

	// 写库这条要能公开读到：登录页靠它拿默认配色
	var row model.SysConfig
	if err := db.First(&row, "config_key = ?", uipref.Key).Error; err != nil {
		t.Fatalf("参数未落库: %v", err)
	}
	if !row.Public {
		t.Fatal("系统默认外观必须标记为公开")
	}
	pub, err = svc.Public(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if pub[uipref.Key] != saved {
		t.Fatalf("公开配置里的主题 = %q, want %q", pub[uipref.Key], saved)
	}

	// 覆盖写：不应该产生第二条记录
	if _, err := svc.SetDefaultTheme(ctx, `{"color":"#0f766e"}`); err != nil {
		t.Fatal(err)
	}
	var n int64
	db.Model(&model.SysConfig{}).Where("config_key = ?", uipref.Key).Count(&n)
	if n != 1 {
		t.Fatalf("主题参数应只有一条，实际 %d", n)
	}

	if err := svc.ClearDefaultTheme(ctx); err != nil {
		t.Fatalf("清除失败: %v", err)
	}
	if got, _ := svc.DefaultTheme(ctx); got != "" {
		t.Fatalf("清除后应为空，得到 %q", got)
	}
	// 清除后能在同一张表上重建（软删残留会撞唯一索引）
	if _, err := svc.SetDefaultTheme(ctx, `{"dark":true}`); err != nil {
		t.Fatalf("清除后重建失败: %v", err)
	}
	var total int64
	db.Unscoped().Model(&model.SysConfig{}).Where("config_key = ?", uipref.Key).Count(&total)
	if total != 1 {
		t.Fatalf("清除应硬删，残留 %d 条", total)
	}
}

// TestDefaultThemeRejectsBadPayload 坏 payload 不得写库。
func TestDefaultThemeRejectsBadPayload(t *testing.T) {
	svc, db := newThemeService(t)
	ctx := context.Background()
	if _, err := svc.SetDefaultTheme(ctx, `{"color":`); err == nil {
		t.Fatal("非法 JSON 应该报错")
	}
	var n int64
	db.Model(&model.SysConfig{}).Count(&n)
	if n != 0 {
		t.Fatalf("非法入参不该落库，实际 %d 条", n)
	}
}

// TestPublicCacheInvalidated 管理员改完默认，其他请求不该再拿到 5 分钟前的旧值。
func TestPublicCacheInvalidated(t *testing.T) {
	svc, _ := newThemeService(t)
	ctx := context.Background()

	if _, err := svc.SetDefaultTheme(ctx, `{"dark":false}`); err != nil {
		t.Fatal(err)
	}
	first, err := svc.Public(ctx) // 进缓存
	if err != nil {
		t.Fatal(err)
	}
	if first[uipref.Key] == "" {
		t.Fatal("首次公开配置应带主题")
	}

	if _, err := svc.SetDefaultTheme(ctx, `{"dark":true}`); err != nil {
		t.Fatal(err)
	}
	second, err := svc.Public(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(second[uipref.Key], `"dark":true`) {
		t.Fatalf("缓存未失效，仍是旧值: %s", second[uipref.Key])
	}
}
