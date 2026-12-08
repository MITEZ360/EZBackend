package dept

import (
	"context"
	"path/filepath"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/glebarez/sqlite"

	"github.com/MITEZ360/tenon/internal/apitest"
	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/pkg/errs"
)

func newTestService(t *testing.T) (*Service, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "dept.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	if err := db.AutoMigrate(&model.Dept{}, &model.User{}); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	return NewService(db), db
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

func TestCreateDefaultsAndParentValidation(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()

	d, err := svc.Create(ctx, &Input{Name: "总公司"})
	if err != nil {
		t.Fatalf("创建失败: %v", err)
	}
	if d.ParentID != "0" {
		t.Fatalf("空上级应落成 0，实际 %q", d.ParentID)
	}
	if d.Status != model.StatusEnabled {
		t.Fatalf("未传状态应默认启用，实际 %d", d.Status)
	}

	child, err := svc.Create(ctx, &Input{Name: "研发部", ParentID: d.ID})
	if err != nil {
		t.Fatalf("建子部门失败: %v", err)
	}
	if child.ParentID != d.ID {
		t.Fatalf("上级未保存: %+v", child)
	}

	// 上级不存在就该当场拒绝，否则会造出一棵挂在空气上的子树
	if _, err := svc.Create(ctx, &Input{Name: "野部门", ParentID: "nope"}); !isCode(err, errs.CodeBadRequest) {
		t.Fatalf("上级不存在应 400，实际 %v", err)
	}
}

func TestTreeCountsMembersAndNests(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	root, _ := svc.Create(ctx, &Input{Name: "总公司"})
	child, _ := svc.Create(ctx, &Input{Name: "研发部", ParentID: root.ID})

	mustCreate(t, db, &model.User{Base: model.Base{ID: "u1"}, Username: "a", DeptID: child.ID, Status: 1})
	mustCreate(t, db, &model.User{Base: model.Base{ID: "u2"}, Username: "b", DeptID: child.ID, Status: 1})
	// 没有部门的用户不该算进任何部门
	mustCreate(t, db, &model.User{Base: model.Base{ID: "u3"}, Username: "c", Status: 1})

	tree, err := svc.Tree(ctx)
	if err != nil {
		t.Fatalf("建树失败: %v", err)
	}
	if len(tree) != 1 || tree[0].ID != root.ID {
		t.Fatalf("根应有 1 个，实际 %d", len(tree))
	}
	if len(tree[0].Children) != 1 || tree[0].Children[0].ID != child.ID {
		t.Fatalf("子部门挂错位置: %+v", tree[0].Children)
	}
	if tree[0].Children[0].UserCount != 2 {
		t.Fatalf("子部门人数应为 2，实际 %d", tree[0].Children[0].UserCount)
	}
	if tree[0].UserCount != 0 {
		t.Fatalf("父部门不应累加子部门人数（那是另一层语义），实际 %d", tree[0].UserCount)
	}
}

func TestUpdateGuards(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	root, _ := svc.Create(ctx, &Input{Name: "总公司"})
	child, _ := svc.Create(ctx, &Input{Name: "研发部", ParentID: root.ID})

	if err := svc.Update(ctx, root.ID, &Input{Name: "总公司", ParentID: root.ID}); !isCode(err, errs.CodeBadRequest) {
		t.Fatalf("上级不能是自身，实际 %v", err)
	}
	// 把父部门挂到自己的子部门下会形成环，树的遍历会直接栈溢出
	if err := svc.Update(ctx, root.ID, &Input{Name: "总公司", ParentID: child.ID}); !isCode(err, errs.CodeBadRequest) {
		t.Fatalf("成环必须拒绝，实际 %v", err)
	}
	if err := svc.Update(ctx, "nope", &Input{Name: "x"}); !isCode(err, errs.CodeNotFound) {
		t.Fatalf("不存在应 404，实际 %v", err)
	}
}

func TestUpdateAppliesFields(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	d, _ := svc.Create(ctx, &Input{Name: "旧名"})
	off := int8(0)

	if err := svc.Update(ctx, d.ID, &Input{Name: "新名", Leader: "张三", Phone: "13800000000",
		Email: "a@b.com", Sort: 5, Status: &off}); err != nil {
		t.Fatalf("更新失败: %v", err)
	}
	tree, _ := svc.Tree(ctx)
	got := tree[0]
	if got.Name != "新名" || got.Leader != "张三" || got.Sort != 5 {
		t.Fatalf("字段未更新: %+v", got)
	}
	if got.Status != 0 {
		t.Fatalf("status 应能改成停用，实际 %d", got.Status)
	}
}

func TestDeleteGuards(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	root, _ := svc.Create(ctx, &Input{Name: "总公司"})
	child, _ := svc.Create(ctx, &Input{Name: "研发部", ParentID: root.ID})

	if err := svc.Delete(ctx, root.ID); !isCode(err, errs.CodeConflict) {
		t.Fatalf("有下级时应拒绝删除，实际 %v", err)
	}

	mustCreate(t, db, &model.User{Base: model.Base{ID: "u1"}, Username: "a", DeptID: child.ID, Status: 1})
	if err := svc.Delete(ctx, child.ID); !isCode(err, errs.CodeConflict) {
		t.Fatalf("有成员时应拒绝删除，实际 %v", err)
	}

	if err := db.Delete(&model.User{}, "id = ?", "u1").Error; err != nil {
		t.Fatal(err)
	}
	if err := svc.Delete(ctx, child.ID); err != nil {
		t.Fatalf("空部门应可删除: %v", err)
	}
}

/* ---------------------------------------------------------------- 接口层 */

func TestHandlerEndpoints(t *testing.T) {
	svc, _ := newTestService(t)
	h := NewHandler(svc)

	w, env := apitest.Call(t, h.Create, "POST", "/depts", `{"name":"总公司"}`, nil)
	apitest.Expect(t, w, env, 200)
	var created struct {
		ID string `json:"id"`
	}
	apitest.Decode(t, env, &created)
	if created.ID == "" {
		t.Fatal("创建应返回 id")
	}

	w, env = apitest.Call(t, h.Tree, "GET", "/depts/tree", "", nil)
	apitest.Expect(t, w, env, 200)
	var tree []map[string]any
	apitest.Decode(t, env, &tree)
	if len(tree) != 1 {
		t.Fatalf("树应有 1 个根，实际 %d", len(tree))
	}

	w, env = apitest.Call(t, h.Update, "PUT", "/depts/"+created.ID,
		`{"parentId":"0","name":"总部"}`, apitest.Path(created.ID))
	apitest.Expect(t, w, env, 200)

	w, env = apitest.Call(t, h.Delete, "DELETE", "/depts/"+created.ID, "", apitest.Path(created.ID))
	apitest.Expect(t, w, env, 200)
}

func TestHandlerRejectsBadInput(t *testing.T) {
	svc, _ := newTestService(t)
	h := NewHandler(svc)

	w, _ := apitest.Call(t, h.Create, "POST", "/depts", `{"leader":"缺名字"}`, nil)
	if w.Code != 400 {
		t.Fatalf("缺 name 应 400，实际 %d %s", w.Code, w.Body.String())
	}
	w, _ = apitest.Call(t, h.Create, "POST", "/depts", `{"name":"x","email":"不是邮箱"}`, nil)
	if w.Code != 400 {
		t.Fatalf("邮箱格式不对应 400，实际 %d", w.Code)
	}
	w, _ = apitest.Call(t, h.Create, "POST", "/depts", `{"name":"x","parentId":"nope"}`, nil)
	if w.Code != 400 {
		t.Fatalf("上级不存在应 400，实际 %d", w.Code)
	}
}
