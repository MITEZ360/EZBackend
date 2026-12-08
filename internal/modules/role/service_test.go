package role

import (
	"context"
	"path/filepath"
	"testing"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/glebarez/sqlite"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/authz"
	"github.com/MITEZ360/tenon/internal/platform/cache"
	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/pkg/errs"
	"github.com/MITEZ360/tenon/pkg/query"
)

func newTestService(t *testing.T) (*Service, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "role.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	if err := db.AutoMigrate(&model.Role{}, &model.UserRole{}, &model.RoleMenu{},
		&model.Menu{}, &model.User{}); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	c, err := cache.New(config.Redis{}, zap.NewNop())
	if err != nil {
		t.Fatalf("创建缓存失败: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return NewService(db, authz.NewLoader(db, c, zap.NewNop())), db
}

func statusPtr(v int8) *int8 { return &v }

func mustCreate(t *testing.T, db *gorm.DB, v any) {
	t.Helper()
	if err := db.Create(v).Error; err != nil {
		t.Fatalf("写测试数据失败: %v", err)
	}
}

func listParams() *query.Params {
	return &query.Params{Page: 1, PageSize: 20, Filters: map[string]string{}}
}

func TestCreateAndGet(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()

	r, err := svc.Create(ctx, &Input{Code: "ops", Name: "运维", DataScope: 4, Sort: 3})
	if err != nil {
		t.Fatalf("创建失败: %v", err)
	}
	if r.ID == "" {
		t.Fatal("创建后应回填主键")
	}
	// 不传状态时默认启用，避免新建出来的角色是禁用态、下拉里找不到
	if r.Status != model.StatusEnabled {
		t.Fatalf("默认状态应为启用，实际 %d", r.Status)
	}

	got, err := svc.Get(ctx, r.ID)
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if got.Code != "ops" || got.Name != "运维" || got.Sort != 3 {
		t.Fatalf("字段不符: %+v", got)
	}
}

func TestCreateRejectsDuplicateCode(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	if _, err := svc.Create(ctx, &Input{Code: "dup", Name: "一", DataScope: 4}); err != nil {
		t.Fatal(err)
	}
	_, err := svc.Create(ctx, &Input{Code: "dup", Name: "二", DataScope: 4})
	if err == nil {
		t.Fatal("重复编码必须拒绝")
	}
	var e *errs.Error
	if !asErr(err, &e) || e.Code != errs.CodeConflict {
		t.Fatalf("应是 409 冲突，实际 %v", err)
	}
}

func TestGetMissingReturnsNotFound(t *testing.T) {
	svc, _ := newTestService(t)
	_, err := svc.Get(context.Background(), "nope")
	var e *errs.Error
	if !asErr(err, &e) || e.Code != errs.CodeNotFound {
		t.Fatalf("应是 404，实际 %v", err)
	}
}

func TestListFiltersAndAggregates(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()

	on, _ := svc.Create(ctx, &Input{Code: "on", Name: "启用角色", DataScope: 4})
	// 另建一个停用角色，用来确认状态过滤真的生效
	if _, err := svc.Create(ctx, &Input{Code: "off", Name: "停用角色", DataScope: 4, Status: statusPtr(0)}); err != nil {
		t.Fatal(err)
	}

	// 用户数：只数挂在这个角色下的
	mustCreate(t, db, &model.User{Base: model.Base{ID: "u1"}, Username: "u1", Status: 1})
	mustCreate(t, db, &model.UserRole{UserID: "u1", RoleID: on.ID})
	// 菜单：列表里应带出来
	mustCreate(t, db, &model.RoleMenu{RoleID: on.ID, MenuID: "m1"})

	p := listParams()
	p.Filters["status"] = "1"
	list, total, err := svc.List(ctx, p)
	if err != nil {
		t.Fatalf("列表失败: %v", err)
	}
	if total != 1 {
		t.Fatalf("状态过滤后应只剩启用角色，实际 %d 条", total)
	}
	if list[0].UserCount != 1 {
		t.Fatalf("用户数应为 1，实际 %d", list[0].UserCount)
	}
	if len(list[0].MenuIDs) != 1 || list[0].MenuIDs[0] != "m1" {
		t.Fatalf("菜单 ID 未带出: %v", list[0].MenuIDs)
	}
}

func TestListKeywordSearchesCodeNameDescription(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	if _, err := svc.Create(ctx, &Input{Code: "finance", Name: "财务", Description: "管账", DataScope: 4}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(ctx, &Input{Code: "hr", Name: "人事", Description: "招人", DataScope: 4}); err != nil {
		t.Fatal(err)
	}

	for _, kw := range []string{"fin", "财务", "管账"} {
		p := listParams()
		p.Keyword = kw
		_, total, err := svc.List(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		if total != 1 {
			t.Fatalf("关键字 %q 应命中 1 条，实际 %d", kw, total)
		}
	}
}

func TestListPagination(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	for _, code := range []string{"a", "b", "c"} {
		if _, err := svc.Create(ctx, &Input{Code: code, Name: code, DataScope: 4}); err != nil {
			t.Fatal(err)
		}
	}
	p := listParams()
	p.PageSize = 2
	list, total, err := svc.List(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 || len(list) != 2 {
		t.Fatalf("分页结果不对: total=%d len=%d", total, len(list))
	}
}

func TestAllReturnsOnlyEnabled(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	if _, err := svc.Create(ctx, &Input{Code: "on", Name: "启", DataScope: 4}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(ctx, &Input{Code: "off", Name: "停", DataScope: 4, Status: statusPtr(0)}); err != nil {
		t.Fatal(err)
	}
	list, err := svc.All(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Code != "on" {
		t.Fatalf("下拉只应返回启用角色: %+v", list)
	}
}

func TestUpdate(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	r, _ := svc.Create(ctx, &Input{Code: "ops", Name: "旧名", DataScope: 4, Sort: 1})

	if err := svc.Update(ctx, r.ID, &Input{Code: "ops", Name: "新名", DataScope: 2, Sort: 9}); err != nil {
		t.Fatalf("更新失败: %v", err)
	}
	got, _ := svc.Get(ctx, r.ID)
	if got.Name != "新名" || got.DataScope != 2 || got.Sort != 9 {
		t.Fatalf("更新未生效: %+v", got)
	}
}

func TestUpdateGuards(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	super, err := svc.Create(ctx, &Input{Code: "super", Name: "超管", DataScope: 1})
	if err != nil {
		t.Fatal(err)
	}
	other, _ := svc.Create(ctx, &Input{Code: "other", Name: "其它", DataScope: 4})

	// 内置超管角色编码不可改名：改名会让鉴权里的硬编码判断失效
	if err := svc.Update(ctx, super.ID, &Input{Code: "root", Name: "超管", DataScope: 1}); err == nil {
		t.Fatal("不应允许修改内置角色编码")
	}
	// 改成别人已占用的编码
	if err := svc.Update(ctx, other.ID, &Input{Code: "super", Name: "其它", DataScope: 4}); err == nil {
		t.Fatal("编码冲突必须拒绝")
	}
	// 不存在的角色
	if err := svc.Update(ctx, "nope", &Input{Code: "x", Name: "x", DataScope: 4}); err == nil {
		t.Fatal("更新不存在的角色应报错")
	}
}

func TestUpdateWithoutStatusKeepsEnabled(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	r, _ := svc.Create(ctx, &Input{Code: "ops", Name: "运维", DataScope: 4, Status: statusPtr(0)})
	// 前端编辑时常常不带 status：不能因此把禁用角色悄悄改成启用
	if err := svc.Update(ctx, r.ID, &Input{Code: "ops", Name: "运维", DataScope: 4}); err != nil {
		t.Fatal(err)
	}
	got, _ := svc.Get(ctx, r.ID)
	if got.Status != model.StatusEnabled {
		t.Fatalf("未传状态时按启用处理（与创建一致），实际 %d", got.Status)
	}
}

func TestDelete(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	r, _ := svc.Create(ctx, &Input{Code: "ops", Name: "运维", DataScope: 4})
	mustCreate(t, db, &model.RoleMenu{RoleID: r.ID, MenuID: "m1"})

	if err := svc.Delete(ctx, r.ID); err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	var n int64
	db.Model(&model.RoleMenu{}).Where("role_id = ?", r.ID).Count(&n)
	if n != 0 {
		t.Fatalf("角色的菜单关联应一并清掉，残留 %d 条", n)
	}
}

func TestDeleteGuards(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()

	super, _ := svc.Create(ctx, &Input{Code: "super", Name: "超管", DataScope: 1})
	if err := svc.Delete(ctx, super.ID); err == nil {
		t.Fatal("内置角色不可删除")
	}

	used, _ := svc.Create(ctx, &Input{Code: "used", Name: "在用", DataScope: 4})
	mustCreate(t, db, &model.User{Base: model.Base{ID: "u1"}, Username: "u1", Status: 1})
	mustCreate(t, db, &model.UserRole{UserID: "u1", RoleID: used.ID})
	err := svc.Delete(ctx, used.ID)
	var e *errs.Error
	if !asErr(err, &e) || e.Code != errs.CodeConflict {
		t.Fatalf("角色下还有用户时应 409，实际 %v", err)
	}

	if err := svc.Delete(ctx, "nope"); err == nil {
		t.Fatal("删除不存在的角色应报错")
	}
}

func TestSetMenusReplacesOldAssignments(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	r, _ := svc.Create(ctx, &Input{Code: "ops", Name: "运维", DataScope: 4})

	if err := svc.SetMenus(ctx, r.ID, []string{"m1", "m2"}); err != nil {
		t.Fatalf("设置菜单失败: %v", err)
	}
	ids, err := svc.Menus(ctx, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 {
		t.Fatalf("应有 2 条授权，实际 %v", ids)
	}

	// 整体替换语义：再设一次只剩 m3
	if err := svc.SetMenus(ctx, r.ID, []string{"m3"}); err != nil {
		t.Fatal(err)
	}
	ids, _ = svc.Menus(ctx, r.ID)
	if len(ids) != 1 || ids[0] != "m3" {
		t.Fatalf("应整体替换为 m3，实际 %v", ids)
	}
}

func TestSetMenusSkipsEmptyIDs(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	r, _ := svc.Create(ctx, &Input{Code: "ops", Name: "运维", DataScope: 4})
	// 前端树勾选常会带上空串（父节点未选），落库前要滤掉
	if err := svc.SetMenus(ctx, r.ID, []string{"m1", "", "m2"}); err != nil {
		t.Fatal(err)
	}
	ids, _ := svc.Menus(ctx, r.ID)
	if len(ids) != 2 {
		t.Fatalf("空 ID 应被跳过，实际 %v", ids)
	}
}

func TestSetMenusMissingRole(t *testing.T) {
	svc, _ := newTestService(t)
	err := svc.SetMenus(context.Background(), "nope", []string{"m1"})
	var e *errs.Error
	if !asErr(err, &e) || e.Code != errs.CodeNotFound {
		t.Fatalf("角色不存在应 404，实际 %v", err)
	}
}

// asErr 是 errors.As 的薄封装，测试里反复用，写短一点
func asErr(err error, target **errs.Error) bool {
	e, ok := err.(*errs.Error)
	if ok {
		*target = e
	}
	return ok
}
