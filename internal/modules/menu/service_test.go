package menu

import (
	"context"
	"path/filepath"
	"testing"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/glebarez/sqlite"

	"github.com/MITEZ360/tenon/internal/apitest"
	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/authz"
	"github.com/MITEZ360/tenon/internal/platform/cache"
	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/pkg/errs"
)

func newTestService(t *testing.T) (*Service, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "menu.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	if err := db.AutoMigrate(&model.Menu{}, &model.RoleMenu{}, &model.Role{},
		&model.UserRole{}, &model.User{}); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	c, err := cache.New(config.Redis{}, zap.NewNop())
	if err != nil {
		t.Fatalf("创建缓存失败: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return NewService(db, authz.NewLoader(db, c, zap.NewNop())), db
}

func mustCreate(t *testing.T, db *gorm.DB, v any) {
	t.Helper()
	if err := db.Create(v).Error; err != nil {
		t.Fatalf("写测试数据失败: %v", err)
	}
}

func isCode(err error, code int) bool {
	e, ok := err.(*errs.Error)
	return ok && e.Code == code
}

func menuNode(id, parent, name, typ, perm string) *model.Menu {
	return &model.Menu{Base: model.Base{ID: id}, ParentID: parent, Name: name, Type: typ,
		Perm: perm, Status: model.StatusEnabled, Visible: true}
}

func TestCreateDefaults(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()

	m, err := svc.Create(ctx, &CreateInput{Name: "系统设置", Type: model.MenuDir})
	if err != nil {
		t.Fatalf("创建失败: %v", err)
	}
	// 顶级节点统一落成 "0"：树的根判断同时认 "" 和 "0"，但存的时候要一致，
	// 否则按 parent_id 查子节点会漏。
	if m.ParentID != "0" {
		t.Fatalf("空上级应落成 0，实际 %q", m.ParentID)
	}
	if m.Status != model.StatusEnabled {
		t.Fatalf("未传状态时应默认启用，实际 %d", m.Status)
	}
	if !m.Visible {
		t.Fatal("未传 visible 时应默认可见")
	}
}

func TestCreateRespectsExplicitVisibleAndStatus(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	hidden := false
	m, err := svc.Create(ctx, &CreateInput{Name: "隐藏页", Type: model.MenuPage,
		Visible: &hidden, Status: 1})
	if err != nil {
		t.Fatal(err)
	}
	if m.Visible {
		t.Fatal("显式传 visible=false 应生效（否则「隐藏菜单」这个开关等于没有）")
	}
}

func TestCreateRejectsDuplicatePerm(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	if _, err := svc.Create(ctx, &CreateInput{Name: "用户", Type: model.MenuPage, Perm: "system:user:list"}); err != nil {
		t.Fatal(err)
	}
	_, err := svc.Create(ctx, &CreateInput{Name: "用户2", Type: model.MenuPage, Perm: "system:user:list"})
	if !isCode(err, errs.CodeConflict) {
		t.Fatalf("重复权限标识应 409，实际 %v", err)
	}
	// 没有权限点的目录可以重名创建（perm 为空不参与唯一性判断）
	if _, err := svc.Create(ctx, &CreateInput{Name: "目录A", Type: model.MenuDir}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(ctx, &CreateInput{Name: "目录A", Type: model.MenuDir}); err != nil {
		t.Fatalf("空 perm 不应触发冲突: %v", err)
	}
}

func TestTreeBuildsHierarchy(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	mustCreate(t, db, menuNode("m1", "0", "系统", model.MenuDir, ""))
	mustCreate(t, db, menuNode("m2", "m1", "用户", model.MenuPage, "system:user:list"))
	mustCreate(t, db, menuNode("m3", "m2", "新增", model.MenuButton, "system:user:create"))
	mustCreate(t, db, menuNode("m4", "", "孤儿", model.MenuDir, ""))       // 空上级 = 根
	mustCreate(t, db, menuNode("m5", "gone", "爹没了", model.MenuPage, "")) // 上级不存在，应上提为根

	tree, err := svc.Tree(ctx)
	if err != nil {
		t.Fatalf("建树失败: %v", err)
	}
	if len(tree) != 3 {
		t.Fatalf("根节点应有 3 个（m1 / m4 / 上提的 m5），实际 %d", len(tree))
	}
	byID := indexTree(tree)
	if len(byID["m1"].Children) != 1 || byID["m1"].Children[0].ID != "m2" {
		t.Fatalf("m1 下应挂 m2: %+v", byID["m1"].Children)
	}
	if len(byID["m2"].Children) != 1 || byID["m2"].Children[0].ID != "m3" {
		t.Fatalf("按钮应挂在页面下: %+v", byID["m2"].Children)
	}
	if byID["m5"] == nil {
		t.Fatal("上级丢失的节点不能被丢弃，否则它就成了看不见也删不掉的脏数据")
	}
}

// indexTree 把树摊平成 id -> 节点，便于断言层级
func indexTree(list []*model.Menu) map[string]*model.Menu {
	out := make(map[string]*model.Menu, len(list))
	var walk func([]*model.Menu)
	walk = func(nodes []*model.Menu) {
		for _, m := range nodes {
			out[m.ID] = m
			walk(m.Children)
		}
	}
	walk(list)
	return out
}

func TestTreeDoesNotLeakChildrenBetweenCalls(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	mustCreate(t, db, menuNode("m1", "0", "系统", model.MenuDir, ""))
	mustCreate(t, db, menuNode("m2", "m1", "用户", model.MenuPage, ""))

	first, _ := svc.Tree(ctx)
	second, _ := svc.Tree(ctx)
	if len(first[0].Children) != len(second[0].Children) {
		t.Fatalf("两次建树结果不一致：%d vs %d", len(first[0].Children), len(second[0].Children))
	}
}

func TestUpdateGuards(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	mustCreate(t, db, menuNode("m1", "0", "系统", model.MenuDir, ""))
	mustCreate(t, db, menuNode("m2", "m1", "用户", model.MenuPage, ""))
	mustCreate(t, db, menuNode("m3", "m2", "新增", model.MenuButton, ""))

	if err := svc.Update(ctx, "m1", &CreateInput{ParentID: "m1", Name: "x", Type: model.MenuDir}); !isCode(err, errs.CodeBadRequest) {
		t.Fatalf("上级不能是自身，实际 %v", err)
	}
	if err := svc.Update(ctx, "m1", &CreateInput{ParentID: "m3", Name: "x", Type: model.MenuDir}); !isCode(err, errs.CodeBadRequest) {
		t.Fatalf("不能移到自己的子节点下（会成环），实际 %v", err)
	}
	if err := svc.Update(ctx, "nope", &CreateInput{Name: "x", Type: model.MenuDir}); !isCode(err, errs.CodeNotFound) {
		t.Fatalf("不存在应 404，实际 %v", err)
	}
}

func TestUpdateAppliesFields(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	mustCreate(t, db, menuNode("m1", "0", "旧名", model.MenuDir, ""))
	hidden := false

	if err := svc.Update(ctx, "m1", &CreateInput{ParentID: "0", Name: "新名",
		Type: model.MenuPage, Path: "/x", Perm: "x:list", Sort: 7, Visible: &hidden}); err != nil {
		t.Fatalf("更新失败: %v", err)
	}
	list, _ := svc.List(ctx)
	if list[0].Name != "新名" || list[0].Path != "/x" || list[0].Sort != 7 {
		t.Fatalf("字段未更新: %+v", list[0])
	}
	if list[0].Visible {
		t.Fatal("visible=false 应生效")
	}
}

func TestUpdateKeepsVisibleWhenOmitted(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	mustCreate(t, db, menuNode("m1", "0", "系统", model.MenuDir, ""))
	if err := svc.Update(ctx, "m1", &CreateInput{ParentID: "0", Name: "系统", Type: model.MenuDir}); err != nil {
		t.Fatal(err)
	}
	list, _ := svc.List(ctx)
	if !list[0].Visible {
		t.Fatal("不传 visible 时不该把可见菜单改成隐藏")
	}
}

func TestDeleteGuardsAndCascade(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	mustCreate(t, db, menuNode("m1", "0", "系统", model.MenuDir, ""))
	mustCreate(t, db, menuNode("m2", "m1", "用户", model.MenuPage, "system:user:list"))
	mustCreate(t, db, &model.RoleMenu{RoleID: "r1", MenuID: "m2"})

	if err := svc.Delete(ctx, "m1"); !isCode(err, errs.CodeConflict) {
		t.Fatalf("有子节点时应拒绝删除，实际 %v", err)
	}
	if err := svc.Delete(ctx, "m2"); err != nil {
		t.Fatalf("删除叶子节点失败: %v", err)
	}
	var n int64
	db.Model(&model.RoleMenu{}).Where("menu_id = ?", "m2").Count(&n)
	if n != 0 {
		t.Fatalf("角色授权应一并清掉，残留 %d 条（否则会出现指向不存在菜单的授权）", n)
	}
}

func TestForUserSuperSeesAllEnabled(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	mustCreate(t, db, menuNode("m1", "0", "系统", model.MenuDir, ""))
	mustCreate(t, db, menuNode("m2", "m1", "用户", model.MenuPage, "system:user:list"))
	mustCreate(t, db, menuNode("m3", "m2", "新增", model.MenuButton, "system:user:create"))
	// 停用菜单：超管也不该看到
	off := menuNode("m4", "0", "停用页", model.MenuPage, "x:off")
	off.Status = 0
	mustCreate(t, db, off)

	nav, perms, err := svc.ForUser(ctx, "u1", true)
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if len(nav) != 1 || nav[0].ID != "m1" {
		t.Fatalf("导航只应有 1 个根（停用页被排除），实际 %+v", nav)
	}
	// 按钮不进导航，但权限点要下发
	if len(nav[0].Children) != 1 || nav[0].Children[0].ID != "m2" {
		t.Fatalf("按钮不该出现在导航树里: %+v", nav[0].Children)
	}
	if len(perms) != 2 {
		t.Fatalf("权限点应含页面与按钮两个，实际 %v", perms)
	}
}

func TestForUserRespectsRoleGrants(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	mustCreate(t, db, &model.User{Base: model.Base{ID: "u1"}, Username: "u1", Status: 1})
	mustCreate(t, db, &model.Role{Base: model.Base{ID: "r1"}, Code: "ops", Name: "运维", Status: 1})
	mustCreate(t, db, &model.UserRole{UserID: "u1", RoleID: "r1"})
	mustCreate(t, db, menuNode("m1", "0", "系统", model.MenuDir, ""))
	mustCreate(t, db, menuNode("m2", "m1", "用户", model.MenuPage, "system:user:list"))
	mustCreate(t, db, menuNode("m9", "0", "别人的", model.MenuPage, "other:list"))
	mustCreate(t, db, &model.RoleMenu{RoleID: "r1", MenuID: "m1"})
	mustCreate(t, db, &model.RoleMenu{RoleID: "r1", MenuID: "m2"})

	nav, perms, err := svc.ForUser(ctx, "u1", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(nav) != 1 || nav[0].ID != "m1" {
		t.Fatalf("非超管只应看到已授权菜单: %+v", nav)
	}
	if len(perms) != 1 || perms[0] != "system:user:list" {
		t.Fatalf("未授权菜单的权限点不该下发: %v", perms)
	}
}

func TestForUserHidesInvisiblePages(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	hidden := menuNode("m1", "0", "隐藏页", model.MenuPage, "x:list")
	hidden.Visible = false
	mustCreate(t, db, hidden)

	nav, perms, err := svc.ForUser(ctx, "u1", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(nav) != 0 {
		t.Fatalf("隐藏菜单不该出现在导航里，实际 %+v", nav)
	}
	// 但权限点仍然有效：菜单隐藏只是不显示入口，不代表操作不可用
	if len(perms) != 1 {
		t.Fatalf("隐藏菜单的权限点应保留，实际 %v", perms)
	}
}

func TestRoutePermsDeduplicates(t *testing.T) {
	got := RoutePerms([][2]string{
		{"GET", "system:user:list"},
		{"POST", "system:user:create"},
		{"GET", "system:user:list"},
	})
	if len(got) != 2 {
		t.Fatalf("应去重，实际 %v", got)
	}
}

/* ---------------------------------------------------------------- 接口层 */

func TestHandlerEndpoints(t *testing.T) {
	svc, _ := newTestService(t)
	h := NewHandler(svc)

	w, env := apitest.Call(t, h.Create, "POST", "/menus",
		`{"name":"系统","type":"dir"}`, nil)
	apitest.Expect(t, w, env, 200)
	var created struct {
		ID string `json:"id"`
	}
	apitest.Decode(t, env, &created)
	if created.ID == "" {
		t.Fatal("创建应返回 id")
	}

	w, env = apitest.Call(t, h.List, "GET", "/menus", "", nil)
	apitest.Expect(t, w, env, 200)
	var list []map[string]any
	apitest.Decode(t, env, &list)
	if len(list) != 1 {
		t.Fatalf("列表应有 1 条，实际 %d", len(list))
	}

	w, env = apitest.Call(t, h.Tree, "GET", "/menus/tree", "", nil)
	apitest.Expect(t, w, env, 200)

	w, env = apitest.Call(t, h.Update, "PUT", "/menus/"+created.ID,
		`{"parentId":"0","name":"系统设置","type":"dir"}`, apitest.Path(created.ID))
	apitest.Expect(t, w, env, 200)

	w, env = apitest.Call(t, h.Delete, "DELETE", "/menus/"+created.ID, "", apitest.Path(created.ID))
	apitest.Expect(t, w, env, 200)
}

func TestHandlerRejectsBadInput(t *testing.T) {
	svc, _ := newTestService(t)
	h := NewHandler(svc)

	// type 只允许 dir/menu/button
	w, _ := apitest.Call(t, h.Create, "POST", "/menus", `{"name":"x","type":"page"}`, nil)
	if w.Code != 400 {
		t.Fatalf("类型越界应 400，实际 %d %s", w.Code, w.Body.String())
	}
	// 缺 name
	w, _ = apitest.Call(t, h.Create, "POST", "/menus", `{"type":"dir"}`, nil)
	if w.Code != 400 {
		t.Fatalf("缺必填应 400，实际 %d", w.Code)
	}
	// 删除不存在的菜单（没有子节点）也不该 500
	w, _ = apitest.Call(t, h.Delete, "DELETE", "/menus/nope", "", apitest.Path("nope"))
	if w.Code >= 500 {
		t.Fatalf("删除不存在的菜单不应 5xx，实际 %d", w.Code)
	}
}
