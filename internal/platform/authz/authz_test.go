package authz

import (
	"context"
	"path/filepath"
	"testing"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/glebarez/sqlite"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/cache"
	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/internal/testkit"
)

func newTestLoader(t *testing.T) (*Loader, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "authz.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.Role{}, &model.UserRole{},
		&model.Menu{}, &model.RoleMenu{}); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	c, err := cache.New(config.Redis{}, zap.NewNop())
	if err != nil {
		t.Fatalf("创建缓存失败: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return NewLoader(db, c, zap.NewNop()), db
}

func mustCreate(t *testing.T, db *gorm.DB, v any) {
	t.Helper()
	if err := db.Create(v).Error; err != nil {
		t.Fatalf("写测试数据失败: %v", err)
	}
}

func enabledUser(isSuper bool) *model.User {
	return &model.User{Base: model.Base{ID: "u1"}, Username: "alice", Nickname: "爱丽丝",
		DeptID: "d1", Status: model.StatusEnabled, IsSuper: isSuper}
}

func TestLoadSuperUserGetsWildcard(t *testing.T) {
	l, db := newTestLoader(t)
	mustCreate(t, db, enabledUser(true))

	id, err := l.Load(context.Background(), "u1")
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if !id.Super {
		t.Fatal("超级管理员应标记 Super")
	}
	if _, ok := id.Perms["*"]; !ok {
		t.Fatalf("超级管理员权限应是通配 *，实际 %v", id.Perms)
	}
	if id.Username != "alice" || id.Nickname != "爱丽丝" || id.DeptID != "d1" {
		t.Fatalf("身份字段加载不全: %+v", id)
	}
}

func TestLoadCollectsEnabledMenuPermsOnly(t *testing.T) {
	l, db := newTestLoader(t)
	mustCreate(t, db, enabledUser(false))
	mustCreate(t, db, &model.Role{Base: model.Base{ID: "r1"}, Code: "ops", Name: "运维",
		Status: model.StatusEnabled, DataScope: 4})
	mustCreate(t, db, &model.UserRole{UserID: "u1", RoleID: "r1"})
	// 启用的菜单、带权限点
	mustCreate(t, db, &model.Menu{Base: model.Base{ID: "m1"}, Name: "用户", Perm: "system:user:list",
		Status: model.StatusEnabled})
	// 停用的菜单：不该出现在权限集合里
	mustCreate(t, db, &model.Menu{Base: model.Base{ID: "m2"}, Name: "废弃", Perm: "system:legacy:list",
		Status: 0})
	// 没有权限点的目录
	mustCreate(t, db, &model.Menu{Base: model.Base{ID: "m3"}, Name: "系统", Type: model.MenuDir,
		Status: model.StatusEnabled})
	mustCreate(t, db, &model.RoleMenu{RoleID: "r1", MenuID: "m1"})
	mustCreate(t, db, &model.RoleMenu{RoleID: "r1", MenuID: "m2"})
	mustCreate(t, db, &model.RoleMenu{RoleID: "r1", MenuID: "m3"})

	id, err := l.Load(context.Background(), "u1")
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if _, ok := id.Perms["system:user:list"]; !ok {
		t.Fatalf("缺少启用菜单的权限点: %v", id.Perms)
	}
	if _, ok := id.Perms["system:legacy:list"]; ok {
		t.Fatal("停用菜单的权限点不应下发")
	}
	if len(id.Perms) != 1 {
		t.Fatalf("空权限点不该占位，实际 %v", id.Perms)
	}
	if len(id.Roles) != 1 || id.Roles[0] != "ops" {
		t.Fatalf("角色编码不全: %v", id.Roles)
	}
}

func TestLoadRejectsDisabledAndMissingUser(t *testing.T) {
	l, db := newTestLoader(t)
	mustCreate(t, db, &model.User{Base: model.Base{ID: "u2"}, Username: "bob", Status: 0})

	if _, err := l.Load(context.Background(), "u2"); err == nil {
		t.Fatal("禁用账号必须被拒")
	}
	if _, err := l.Load(context.Background(), "nobody"); err == nil {
		t.Fatal("不存在的账号必须报错")
	}
}

func TestLoadCachesAndInvalidateRefreshes(t *testing.T) {
	l, db := newTestLoader(t)
	ctx := context.Background()
	mustCreate(t, db, enabledUser(false))
	mustCreate(t, db, &model.Role{Base: model.Base{ID: "r1"}, Code: "ops", Name: "运维",
		Status: model.StatusEnabled})
	mustCreate(t, db, &model.UserRole{UserID: "u1", RoleID: "r1"})
	mustCreate(t, db, &model.Menu{Base: model.Base{ID: "m1"}, Name: "用户", Perm: "system:user:list",
		Status: model.StatusEnabled})
	mustCreate(t, db, &model.RoleMenu{RoleID: "r1", MenuID: "m1"})

	if _, err := l.Load(ctx, "u1"); err != nil {
		t.Fatal(err)
	}

	// 绕过服务层直接改库：缓存还在，读到的应该仍是旧值
	if err := db.Model(&model.User{}).Where("id = ?", "u1").Update("nickname", "改名了").Error; err != nil {
		t.Fatal(err)
	}
	cached, err := l.Load(ctx, "u1")
	if err != nil {
		t.Fatal(err)
	}
	if cached.Nickname != "爱丽丝" {
		t.Fatalf("应命中缓存，实际拿到 %q", cached.Nickname)
	}

	// 权限变更后调用 Invalidate，下一次加载应回源
	l.Invalidate(ctx)
	fresh, err := l.Load(ctx, "u1")
	if err != nil {
		t.Fatal(err)
	}
	if fresh.Nickname != "改名了" {
		t.Fatalf("失效后应重新读库，实际 %q", fresh.Nickname)
	}
}

func TestLoadCachedDisabledAccountStillRejected(t *testing.T) {
	// 账号在缓存有效期内被禁用：缓存里那份也要拦住，不能只信版本号
	l, db := newTestLoader(t)
	ctx := context.Background()
	mustCreate(t, db, enabledUser(false))
	if _, err := l.Load(ctx, "u1"); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.User{}).Where("id = ?", "u1").Update("status", 0).Error; err != nil {
		t.Fatal(err)
	}
	l.Invalidate(ctx)
	if _, err := l.Load(ctx, "u1"); err == nil {
		t.Fatal("禁用后必须拒绝")
	}
}

func TestVersionStartsAtZeroAndAdvancesOnInvalidate(t *testing.T) {
	// 版本号从 0 起步：第一次 Invalidate 才会真的换 key。
	// 若这里返回 1，而 Incr 首次也返回 1，第一次失效等于没发生。
	l, _ := newTestLoader(t)
	ctx := context.Background()
	if got := l.version(ctx); got != 0 {
		t.Fatalf("空缓存下版本号应为 0，实际 %d", got)
	}
	l.Invalidate(ctx)
	if got := l.version(ctx); got != 1 {
		t.Fatalf("失效后版本号应为 1，实际 %d", got)
	}
	l.Invalidate(ctx)
	if got := l.version(ctx); got != 2 {
		t.Fatalf("再次失效后版本号应为 2，实际 %d", got)
	}
}

// 缓存整体不可用时，权限必须回源数据库：多实例里 Redis 抖一下
// 不该让所有人变成「无权限」或被挡在门外。
func TestLoadWhenCacheUnavailable(t *testing.T) {
	l, db := newTestLoader(t)
	l.c = testkit.NewCache().Block("all")

	u := &model.User{Username: "nocache", Status: model.StatusEnabled}
	mustCreate(t, db, u)
	r := &model.Role{Code: "ops", Name: "运维", Status: model.StatusEnabled}
	mustCreate(t, db, r)
	mustCreate(t, db, &model.UserRole{UserID: u.ID, RoleID: r.ID})
	m := &model.Menu{Name: "用户", Perm: "user:list", Status: model.StatusEnabled}
	mustCreate(t, db, m)
	mustCreate(t, db, &model.RoleMenu{RoleID: r.ID, MenuID: m.ID})

	id, err := l.Load(context.Background(), u.ID)
	if err != nil {
		t.Fatalf("缓存不可用时权限应回源成功: %v", err)
	}
	if _, ok := id.Perms["user:list"]; !ok || len(id.Perms) != 1 {
		t.Fatalf("权限点不符: %+v", id.Perms)
	}

	// 禁用账号仍然要拒绝：降级只允许「少缓存」，不允许「少校验」。
	if err := db.Model(&model.User{}).Where("id = ?", u.ID).
		Update("status", model.StatusDisabled).Error; err != nil {
		t.Fatalf("禁用用户失败: %v", err)
	}
	if _, err := l.Load(context.Background(), u.ID); err == nil {
		t.Fatal("缓存不可用时也必须识别出账号已禁用")
	}
}
