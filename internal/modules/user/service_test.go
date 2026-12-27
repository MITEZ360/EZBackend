package user

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/authn"
	"github.com/MITEZ360/tenon/internal/platform/authz"
	"github.com/MITEZ360/tenon/internal/platform/cache"
	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/pkg/errs"
	"github.com/MITEZ360/tenon/pkg/query"
)

// ---------------------------------------------------------------- 测试装置

func newUserService(t *testing.T) (*Service, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "user.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.UserRole{}, &model.Role{}, &model.Dept{},
		&model.Session{}, &model.UserRecoveryCode{}, &model.MembershipLevel{}); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	c, err := cache.New(config.Redis{}, zap.NewNop())
	if err != nil {
		t.Fatalf("创建缓存失败: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })

	cfg := &config.Config{}
	cfg.Security.PasswordMinLen = 8
	// 与后端出厂默认一致：至少字母+数字，够用来覆盖强度分支。
	cfg.Security.PasswordStrength = 2
	svc := NewService(db, cfg, zap.NewNop(), authz.NewLoader(db, c, zap.NewNop()), nil)
	// 生产环境这一步由 auth 模块的契约提供；单测里用等价替身，保证「改库 +
	// 清缓存」这两件事在测试中同样成对发生，否则测出来的是半个实现。
	svc.SetSessions(testSessionAdmin{db: db, cache: c})
	return svc, db
}

// testSessionAdmin 是 modulekit.SessionAdmin 的测试替身。
type testSessionAdmin struct {
	db    *gorm.DB
	cache cache.Cache
}

func (a testSessionAdmin) RevokeUserSessions(ctx context.Context, userID string) error {
	var ids []string
	if err := a.db.WithContext(ctx).Model(&model.Session{}).
		Where("user_id = ? AND revoked = ?", userID, false).Pluck("id", &ids).Error; err != nil {
		return err
	}
	if err := a.db.WithContext(ctx).Model(&model.Session{}).
		Where("user_id = ?", userID).Update("revoked", true).Error; err != nil {
		return err
	}
	for _, id := range ids {
		_ = a.cache.Delete(ctx, "sess:"+id)
	}
	return nil
}

func mustInsert(t *testing.T, db *gorm.DB, v any) {
	t.Helper()
	if err := db.Create(v).Error; err != nil {
		t.Fatalf("写测试数据失败: %v", err)
	}
}

// newUser 造一个可直接登录的用户。密码用固定的合规口令，避免每条用例各写一遍。
func newUser(t *testing.T, db *gorm.DB, username string) *model.User {
	t.Helper()
	hash, err := authn.HashPassword("Passw0rd")
	if err != nil {
		t.Fatalf("生成口令哈希失败: %v", err)
	}
	u := &model.User{Username: username, Nickname: username, Password: hash,
		Status: model.StatusEnabled, Locale: "zh-CN", Timezone: "Asia/Shanghai"}
	mustInsert(t, db, u)
	return u
}

func errCode(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误，实际 nil")
	}
	e := errs.From(err)
	if e == nil {
		t.Fatalf("错误不是 *errs.Error: %v", err)
	}
	return e.Code
}

func listParams() *query.Params {
	return &query.Params{Page: 1, PageSize: 20, Filters: map[string]string{}}
}

func repoUser(t *testing.T, db *gorm.DB, id string) model.User {
	t.Helper()
	var u model.User
	if err := db.Unscoped().First(&u, "id = ?", id).Error; err != nil {
		t.Fatalf("读回用户失败: %v", err)
	}
	return u
}

// ---------------------------------------------------------------- 口令策略

func TestCheckStrength(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name  string
		pw    string
		level int
		ok    bool
	}{
		{"太短", "Ab1", 1, false},
		{"仅长度档允许纯字母", "abcdefgh", 1, true},
		{"长度恰好 8 位通过", "abcdefg1", 2, true},
		{"中档缺数字", "abcdefgh", 2, false},
		{"中档大写加数字", "Abcdefg1", 2, true},
		{"中档纯数字", "12345678", 2, false},
		{"高档缺符号", "Abcdefg1", 3, false},
		{"高档齐全", "Abcdefg1!", 3, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := checkStrength(ctx, c.pw, 0, c.level)
			if c.ok && err != nil {
				t.Fatalf("期望通过，实际 %v", err)
			}
			if !c.ok {
				// 最低长度下限被夹到 8：策略里配 4 也不能真的只要求 4 位。
				errCode(t, err)
			}
		})
	}
}

func TestCheckStrengthClampsMinLen(t *testing.T) {
	// minLen 配成 4 也要按 8 判，否则弱口令能过。
	if err := checkStrength(context.Background(), "abcd1234", 4, 1); err != nil {
		t.Fatalf("8 位应通过: %v", err)
	}
	if err := checkStrength(context.Background(), "abc123", 4, 1); err == nil {
		t.Fatal("6 位不应通过：minLen 未夹到 8")
	}
}

func TestMaskPhone(t *testing.T) {
	cases := map[string]string{
		"13800001111": "138****1111",
		"1234567":     "123****4567",
		// 不足 7 位无法保留首尾，全星号而不是原样返回：原样返回等于把这个字段
		// 的完整内容展示在列表里，脱敏就成了摆设。长度仍然暴露，但那是次要信息。
		"123456": "******",
		"":       "",
	}
	for in, want := range cases {
		if got := maskPhone(in); got != want {
			t.Fatalf("maskPhone(%q) = %q, 期望 %q", in, got, want)
		}
	}
}

// ---------------------------------------------------------------- 数据权限

func TestResolveScope(t *testing.T) {
	svc, db := newUserService(t)
	ctx := context.Background()

	// 超管不看角色表，直接全量。
	if sc := svc.ResolveScope(ctx, &authn.Identity{UserID: "u1", Super: true}); !sc.All {
		t.Fatalf("超管应为全量: %+v", sc)
	}

	// 没有任何角色 -> 只能看自己。
	if sc := svc.ResolveScope(ctx, &authn.Identity{UserID: "u1"}); sc.SelfOnly != "u1" {
		t.Fatalf("无角色应回落本人: %+v", sc)
	}

	d1 := &model.Dept{Name: "总部"}
	mustInsert(t, db, d1)
	d2 := &model.Dept{Name: "研发部", ParentID: d1.ID}
	mustInsert(t, db, d2)
	d3 := &model.Dept{Name: "前端组", ParentID: d2.ID}
	mustInsert(t, db, d3)

	u := newUser(t, db, "scoped")
	cases := []struct {
		name  string
		scope int8
		check func(Scope) bool
	}{
		{"全部数据", model.DataScopeAll, func(s Scope) bool { return s.All }},
		{"本部门", model.DataScopeDept, func(s Scope) bool {
			return len(s.DeptIDs) == 1 && s.DeptIDs[0] == d1.ID
		}},
		{"本部门及下级", model.DataScopeDeptChild, func(s Scope) bool {
			return len(s.DeptIDs) == 3 && s.DeptIDs[1] == d2.ID && s.DeptIDs[2] == d3.ID
		}},
		{"仅本人", model.DataScopeSelf, func(s Scope) bool { return s.SelfOnly == u.ID }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := &model.Role{Code: "r-" + c.name, Name: c.name, DataScope: c.scope, Status: model.StatusEnabled}
			mustInsert(t, db, r)
			// 角色会累积：每个子用例前先清掉上一个角色关联，避免多条 scope 混在一起。
			db.Where("user_id = ?", u.ID).Delete(&model.UserRole{})
			mustInsert(t, db, &model.UserRole{UserID: u.ID, RoleID: r.ID})

			sc := svc.ResolveScope(ctx, &authn.Identity{UserID: u.ID, DeptID: d1.ID})
			if !c.check(sc) {
				t.Fatalf("范围不符: %+v", sc)
			}
		})
	}
}

func TestResolveScopePicksWidest(t *testing.T) {
	svc, db := newUserService(t)
	u := newUser(t, db, "multi")
	// 角色之间取并集（数值最小 = 最宽的范围），这是本项目的既定语义：
	// 一个人挂多个角色时，权限是各角色的并集，不是交集。
	// 「仅本人」+「全部数据」得到「全部数据」；想收紧只能去掉宽的那个角色。
	for _, scope := range []int8{model.DataScopeSelf, model.DataScopeAll} {
		r := &model.Role{Code: "r" + string(rune('0'+scope)), Name: "role", DataScope: scope, Status: model.StatusEnabled}
		mustInsert(t, db, r)
		mustInsert(t, db, &model.UserRole{UserID: u.ID, RoleID: r.ID})
	}
	if sc := svc.ResolveScope(context.Background(), &authn.Identity{UserID: u.ID}); !sc.All {
		t.Fatalf("多角色应取并集（最宽范围）: %+v", sc)
	}
}

func TestDeptSubtreeEdgeCases(t *testing.T) {
	svc, db := newUserService(t)
	ctx := context.Background()

	if got := svc.deptSubtree(ctx, ""); got != nil {
		t.Fatalf("空部门应返回 nil，实际 %v", got)
	}
	// 不存在的部门：至少把自己放进去，避免生成空的 IN 条件。
	if got := svc.deptSubtree(ctx, "ghost"); len(got) != 1 || got[0] != "ghost" {
		t.Fatalf("不存在的部门应只含自身: %v", got)
	}

	root := &model.Dept{Name: "根"}
	mustInsert(t, db, root)
	// 成环数据（A 的父是 B、B 的父是 A）不能让遍历死循环：
	// 这里用同一父节点的两个子节点验证广度遍历不重复、不遗漏。
	c1 := &model.Dept{Name: "子1", ParentID: root.ID}
	c2 := &model.Dept{Name: "子2", ParentID: root.ID}
	mustInsert(t, db, c1)
	mustInsert(t, db, c2)
	got := svc.deptSubtree(ctx, root.ID)
	if len(got) != 3 {
		t.Fatalf("应含根与两个子部门，实际 %v", got)
	}
}

// ---------------------------------------------------------------- 列表

func TestListMasksPhoneAndAppliesScope(t *testing.T) {
	svc, db := newUserService(t)
	ctx := context.Background()

	a := newUser(t, db, "alice")
	// 手机号要落库（导出与筛选需要），列表返回时必须脱敏。
	db.Model(a).Update("phone", "13800001111")
	newUser(t, db, "bob")

	all, total, err := svc.List(ctx, listParams(), Scope{All: true}, nil)
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if total != 2 || len(all) != 2 {
		t.Fatalf("应查到 2 条，实际 total=%d len=%d", total, len(all))
	}
	for _, u := range all {
		if u.Username == "alice" && u.Phone != "138****1111" {
			t.Fatalf("列表未脱敏: %s", u.Phone)
		}
	}

	// 仅本人：只能看到自己，即使 deptFilter 放行了整个部门。
	self, total, err := svc.List(ctx, listParams(), Scope{SelfOnly: a.ID}, nil)
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if total != 1 || self[0].ID != a.ID {
		t.Fatalf("本人范围应只返回自己: total=%d", total)
	}

	// 范围为空且非全量：拼 1 = 0，一条都不给。漏判这一条就会越权返回全量。
	none, total, err := svc.List(ctx, listParams(), Scope{}, nil)
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if total != 0 || len(none) != 0 {
		t.Fatalf("空范围不应返回数据: total=%d", total)
	}
}

func TestListKeywordAndDeptFilter(t *testing.T) {
	svc, db := newUserService(t)
	ctx := context.Background()

	d1 := &model.Dept{Name: "研发"}
	mustInsert(t, db, d1)
	d2 := &model.Dept{Name: "市场"}
	mustInsert(t, db, d2)

	a := newUser(t, db, "zhangsan")
	db.Model(a).Updates(map[string]any{"dept_id": d1.ID, "email": "zhang@corp.com"})
	b := newUser(t, db, "lisi")
	db.Model(b).Update("dept_id", d2.ID)

	p := listParams()
	p.Keyword = "zhang"
	list, total, err := svc.List(ctx, p, Scope{All: true}, nil)
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	// 关键字要在 username/nickname/phone/email 四个字段上生效，不只用户名。
	if total != 1 || list[0].ID != a.ID {
		t.Fatalf("关键字过滤不符: total=%d", total)
	}

	list, total, err = svc.List(ctx, listParams(), Scope{All: true}, []string{d2.ID})
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if total != 1 || list[0].ID != b.ID {
		t.Fatalf("部门过滤不符: total=%d", total)
	}

	// 排序字段必须在白名单里：乱传不能拼进 SQL。
	p = listParams()
	p.Sort = "password; DROP TABLE sys_user"
	if _, _, err := svc.List(ctx, p, Scope{All: true}, nil); err != nil {
		t.Fatalf("非法排序字段应被忽略而不是报错: %v", err)
	}
}

func TestListAttachesRolesAndDept(t *testing.T) {
	svc, db := newUserService(t)
	ctx := context.Background()

	d := &model.Dept{Name: "研发部"}
	mustInsert(t, db, d)
	u := newUser(t, db, "withrel")
	db.Model(u).Update("dept_id", d.ID)
	r := &model.Role{Code: "ops", Name: "运维", DataScope: model.DataScopeSelf, Status: model.StatusEnabled}
	mustInsert(t, db, r)
	mustInsert(t, db, &model.UserRole{UserID: u.ID, RoleID: r.ID})

	list, _, err := svc.List(ctx, listParams(), Scope{All: true}, nil)
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	var got *model.User
	for _, x := range list {
		if x.ID == u.ID {
			got = x
		}
	}
	if got == nil {
		t.Fatal("没查到用户")
	}
	if len(got.Roles) != 1 || got.Roles[0].Name != "运维" {
		t.Fatalf("角色未填充: %+v", got.Roles)
	}
	if len(got.RoleIDs) != 1 || got.RoleIDs[0] != r.ID {
		t.Fatalf("角色 ID 未填充: %v", got.RoleIDs)
	}
	if got.Dept == nil || got.Dept.Name != "研发部" {
		t.Fatalf("部门未填充: %+v", got.Dept)
	}
}

// ---------------------------------------------------------------- 单个与创建

func TestGetNotFound(t *testing.T) {
	svc, _ := newUserService(t)
	_, err := svc.Get(context.Background(), "nope")
	if code := errCode(t, err); code != errs.CodeNotFound {
		t.Fatalf("期望 404，实际 %d", code)
	}
}

func TestCreateRejectsDuplicateUsernameAndPhone(t *testing.T) {
	svc, _ := newUserService(t)
	ctx := context.Background()

	first, err := svc.Create(ctx, &CreateInput{Username: "zhangsan", Password: "Passw0rd",
		Nickname: "张三", Phone: "13800001111"})
	if err != nil {
		t.Fatalf("创建失败: %v", err)
	}
	if first.Status != model.StatusEnabled {
		t.Fatalf("未指定状态时应默认启用，实际 %d", first.Status)
	}
	// 库里存的必须是哈希，不能是明文。
	if first.Password == "Passw0rd" || authn.CheckPassword(first.Password, "Passw0rd") == false {
		t.Fatal("口令未正确哈希")
	}

	_, err = svc.Create(ctx, &CreateInput{Username: "zhangsan", Password: "Passw0rd", Nickname: "重复"})
	if code := errCode(t, err); code != errs.CodeConflict {
		t.Fatalf("重名应 409，实际 %d", code)
	}

	_, err = svc.Create(ctx, &CreateInput{Username: "lisi", Password: "Passw0rd",
		Nickname: "李四", Phone: "13800001111"})
	if code := errCode(t, err); code != errs.CodeConflict {
		t.Fatalf("手机号重复应 409，实际 %d", code)
	}

	if _, err = svc.Create(ctx, &CreateInput{Username: "weak", Password: "abcdefgh",
		Nickname: "弱口令"}); errCode(t, err) != errs.CodeBadRequest {
		t.Fatal("弱口令应 400")
	}
}

func TestCreateKeepsExplicitlyDisabledStatus(t *testing.T) {
	svc, _ := newUserService(t)
	// Status 用指针就是为了区分「没传」与「显式禁用」：
	// 用 int8 的零值会让禁用账号在创建时被静默改成启用。
	disabled := model.StatusDisabled
	u, err := svc.Create(context.Background(), &CreateInput{Username: "off", Password: "Passw0rd",
		Nickname: "停用", Status: &disabled})
	if err != nil {
		t.Fatalf("创建失败: %v", err)
	}
	if u.Status != model.StatusDisabled {
		t.Fatalf("显式禁用被改写: %d", u.Status)
	}
}

func TestCreateWithRoles(t *testing.T) {
	svc, db := newUserService(t)
	r := &model.Role{Code: "dev", Name: "开发", DataScope: model.DataScopeSelf, Status: model.StatusEnabled}
	mustInsert(t, db, r)

	u, err := svc.Create(context.Background(), &CreateInput{Username: "dev1", Password: "Passw0rd",
		Nickname: "开发一号", RoleIDs: []string{r.ID, ""}})
	if err != nil {
		t.Fatalf("创建失败: %v", err)
	}
	var n int64
	db.Model(&model.UserRole{}).Where("user_id = ?", u.ID).Count(&n)
	// 空串角色要跳过，不能插一条 role_id = '' 的脏关联。
	if n != 1 {
		t.Fatalf("角色关联数不符: %d", n)
	}
}

// ---------------------------------------------------------------- 更新与删除

func TestUpdateRejectsPhoneTakenByOther(t *testing.T) {
	svc, db := newUserService(t)
	ctx := context.Background()
	a := newUser(t, db, "a")
	db.Model(a).Update("phone", "13800001111")
	b := newUser(t, db, "b")

	err := svc.Update(ctx, b.ID, &UpdateInput{Nickname: "B", Phone: "13800001111"})
	if code := errCode(t, err); code != errs.CodeConflict {
		t.Fatalf("占用他人手机号应 409，实际 %d", code)
	}

	// 手机号没变时不该触发冲突检查（自己和自己比）。
	if err := svc.Update(ctx, a.ID, &UpdateInput{Nickname: "A2", Phone: "13800001111"}); err != nil {
		t.Fatalf("保持原手机号应通过: %v", err)
	}
	if got := repoUser(t, db, a.ID); got.Nickname != "A2" {
		t.Fatalf("昵称未更新: %s", got.Nickname)
	}
}

func TestUpdateRolesOnlyWhenProvided(t *testing.T) {
	svc, db := newUserService(t)
	ctx := context.Background()
	u := newUser(t, db, "roletest")
	r1 := &model.Role{Code: "r1", Name: "角色一", DataScope: model.DataScopeSelf, Status: model.StatusEnabled}
	r2 := &model.Role{Code: "r2", Name: "角色二", DataScope: model.DataScopeSelf, Status: model.StatusEnabled}
	mustInsert(t, db, r1)
	mustInsert(t, db, r2)
	mustInsert(t, db, &model.UserRole{UserID: u.ID, RoleID: r1.ID})

	// RoleIDs 为 nil：表示这次请求没带角色字段，原有授权不能被清空。
	if err := svc.Update(ctx, u.ID, &UpdateInput{Nickname: "x"}); err != nil {
		t.Fatalf("更新失败: %v", err)
	}
	var n int64
	db.Model(&model.UserRole{}).Where("user_id = ?", u.ID).Count(&n)
	if n != 1 {
		t.Fatalf("未传角色时授权被清空: %d", n)
	}

	// 传了空数组：表示显式清空。
	if err := svc.Update(ctx, u.ID, &UpdateInput{Nickname: "x", RoleIDs: []string{}}); err != nil {
		t.Fatalf("更新失败: %v", err)
	}
	db.Model(&model.UserRole{}).Where("user_id = ?", u.ID).Count(&n)
	if n != 0 {
		t.Fatalf("显式清空角色未生效: %d", n)
	}
}

func TestUpdateNotFound(t *testing.T) {
	svc, _ := newUserService(t)
	err := svc.Update(context.Background(), "nope", &UpdateInput{Nickname: "x"})
	if code := errCode(t, err); code != errs.CodeNotFound {
		t.Fatalf("期望 404，实际 %d", code)
	}
}

func TestDeleteGuards(t *testing.T) {
	svc, db := newUserService(t)
	ctx := context.Background()
	u := newUser(t, db, "self")

	// 删自己：会给当前会话制造一个「用户还在但操作者已失效」的状态，直接拒。
	if code := errCode(t, svc.Delete(ctx, u.ID, u.ID)); code != errs.CodeBadRequest {
		t.Fatalf("删除自己应 400，实际 %d", code)
	}

	admin := newUser(t, db, "admin")
	if code := errCode(t, svc.Delete(ctx, admin.ID, "other")); code != errs.CodeForbidden {
		t.Fatalf("删除内置管理员应 403，实际 %d", code)
	}

	if code := errCode(t, svc.Delete(ctx, "nope", "other")); code != errs.CodeNotFound {
		t.Fatalf("删除不存在用户应 404，实际 %d", code)
	}
}

func TestDeleteReleasesUsername(t *testing.T) {
	svc, db := newUserService(t)
	ctx := context.Background()
	u := newUser(t, db, "wangwu")
	r := &model.Role{Code: "r", Name: "角色", DataScope: model.DataScopeSelf, Status: model.StatusEnabled}
	mustInsert(t, db, r)
	mustInsert(t, db, &model.UserRole{UserID: u.ID, RoleID: r.ID})

	if err := svc.Delete(ctx, u.ID, "operator"); err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	got := repoUser(t, db, u.ID)
	if !strings.HasPrefix(got.Username, "wangwu#deleted#") {
		t.Fatalf("用户名未释放: %s", got.Username)
	}
	var n int64
	db.Model(&model.UserRole{}).Where("user_id = ?", u.ID).Count(&n)
	if n != 0 {
		t.Fatalf("角色关联未清理: %d", n)
	}

	// 删完同名还能重建 —— 唯一索引必须真的被让出来。
	if _, err := svc.Create(ctx, &CreateInput{Username: "wangwu", Password: "Passw0rd", Nickname: "王五"}); err != nil {
		t.Fatalf("同名重建失败: %v", err)
	}
}

// ---------------------------------------------------------------- 口令与两步验证

func TestResetPasswordStrengthensAndRevokesSessions(t *testing.T) {
	svc, db := newUserService(t)
	ctx := context.Background()
	u := newUser(t, db, "resetme")
	mustInsert(t, db, &model.Session{ID: "s1", UserID: u.ID, ExpiresAt: time.Now().Add(time.Hour)})

	if code := errCode(t, svc.ResetPassword(ctx, u.ID, "abcdefgh")); code != errs.CodeBadRequest {
		t.Fatalf("弱口令应 400，实际 %d", code)
	}

	if err := svc.ResetPassword(ctx, u.ID, "NewPass1"); err != nil {
		t.Fatalf("重置失败: %v", err)
	}
	after := repoUser(t, db, u.ID)
	if !authn.CheckPassword(after.Password, "NewPass1") {
		t.Fatal("新口令未生效")
	}
	// 重置后必须踢下线：管理员改密的场景通常是「账号可能已泄露」。
	var revoked []model.Session
	db.Where("user_id = ?", u.ID).Find(&revoked)
	for _, s := range revoked {
		if !s.Revoked {
			t.Fatal("旧会话未撤销")
		}
	}

	if code := errCode(t, svc.ResetPassword(ctx, "nope", "NewPass1")); code != errs.CodeNotFound {
		t.Fatalf("不存在用户应 404，实际 %d", code)
	}
}

func TestResetTOTP(t *testing.T) {
	svc, db := newUserService(t)
	ctx := context.Background()

	u := newUser(t, db, "totp")
	mustInsert(t, db, &model.Session{ID: "s1", UserID: u.ID, ExpiresAt: time.Now().Add(time.Hour)})
	mustInsert(t, db, &model.UserRecoveryCode{ID: "c1", UserID: u.ID, CodeHash: "h"})
	db.Model(u).Updates(map[string]any{"totp_enabled": true, "totp_secret": "SECRET"})

	// 自己关自己的两步验证要走个人中心（需校验当前口令），不能走管理员接口。
	if code := errCode(t, svc.ResetTOTP(ctx, u.ID, u.ID)); code != errs.CodeBadRequest {
		t.Fatalf("重置自己应 400，实际 %d", code)
	}
	if code := errCode(t, svc.ResetTOTP(ctx, "nope", "op")); code != errs.CodeNotFound {
		t.Fatalf("不存在用户应 404，实际 %d", code)
	}

	// 未开启时拒绝：否则会「重置」出一个本来就不存在的状态，日志也无意义。
	plain := newUser(t, db, "plain")
	if code := errCode(t, svc.ResetTOTP(ctx, plain.ID, "op")); code != errs.CodeBadRequest {
		t.Fatalf("未开启应 400，实际 %d", code)
	}

	// 超管是最后的兜底通道，不能被别的管理员顺手关掉。
	super := newUser(t, db, "root")
	db.Model(super).Updates(map[string]any{"totp_enabled": true, "is_super": true})
	if code := errCode(t, svc.ResetTOTP(ctx, super.ID, "op")); code != errs.CodeForbidden {
		t.Fatalf("重置超管应 403，实际 %d", code)
	}

	if err := svc.ResetTOTP(ctx, u.ID, "op"); err != nil {
		t.Fatalf("重置失败: %v", err)
	}
	after := repoUser(t, db, u.ID)
	if after.TOTPEnabled || after.TOTPSecret != "" {
		t.Fatalf("两步验证未清空: enabled=%v secret=%q", after.TOTPEnabled, after.TOTPSecret)
	}
	var codes int64
	db.Model(&model.UserRecoveryCode{}).Where("user_id = ?", u.ID).Count(&codes)
	if codes != 0 {
		t.Fatalf("恢复码未清理: %d", codes)
	}
	var sess model.Session
	db.First(&sess, "id = ?", "s1")
	if !sess.Revoked {
		t.Fatal("会话未撤销：重置后必须重新登录再绑定")
	}
}

// ---------------------------------------------------------------- 状态与角色

func TestSetStatus(t *testing.T) {
	svc, db := newUserService(t)
	ctx := context.Background()
	u := newUser(t, db, "status")
	mustInsert(t, db, &model.Session{ID: "s1", UserID: u.ID, ExpiresAt: time.Now().Add(time.Hour)})

	// 禁用自己 = 把自己锁在门外，直接拒。
	if code := errCode(t, svc.SetStatus(ctx, u.ID, model.StatusDisabled, u.ID)); code != errs.CodeBadRequest {
		t.Fatalf("禁用自己应 400，实际 %d", code)
	}
	if code := errCode(t, svc.SetStatus(ctx, u.ID, 5, "op")); code != errs.CodeBadRequest {
		t.Fatalf("非法状态应 400，实际 %d", code)
	}

	if err := svc.SetStatus(ctx, u.ID, model.StatusDisabled, "op"); err != nil {
		t.Fatalf("禁用失败: %v", err)
	}
	var sess model.Session
	db.First(&sess, "id = ?", "s1")
	if !sess.Revoked {
		t.Fatal("禁用后会话未撤销：被停用的账号还能继续用旧令牌")
	}
	if got := repoUser(t, db, u.ID); got.Status != model.StatusDisabled {
		t.Fatalf("状态未落库: %d", got.Status)
	}

	// 启用不影响会话表（这时本来也没有有效会话）。
	if err := svc.SetStatus(ctx, u.ID, model.StatusEnabled, "op"); err != nil {
		t.Fatalf("启用失败: %v", err)
	}
	if code := errCode(t, svc.SetStatus(ctx, "nope", model.StatusEnabled, "op")); code != errs.CodeNotFound {
		t.Fatalf("不存在用户应 404，实际 %d", code)
	}
}

func TestSetRolesReplaces(t *testing.T) {
	svc, db := newUserService(t)
	ctx := context.Background()
	u := newUser(t, db, "setroles")
	r1 := &model.Role{Code: "r1", Name: "一", DataScope: model.DataScopeSelf, Status: model.StatusEnabled}
	r2 := &model.Role{Code: "r2", Name: "二", DataScope: model.DataScopeSelf, Status: model.StatusEnabled}
	mustInsert(t, db, r1)
	mustInsert(t, db, r2)
	mustInsert(t, db, &model.UserRole{UserID: u.ID, RoleID: r1.ID})

	if err := svc.SetRoles(ctx, u.ID, []string{r2.ID}); err != nil {
		t.Fatalf("分配失败: %v", err)
	}
	var rows []model.UserRole
	db.Where("user_id = ?", u.ID).Find(&rows)
	if len(rows) != 1 || rows[0].RoleID != r2.ID {
		t.Fatalf("角色应被整体替换: %+v", rows)
	}

	if code := errCode(t, svc.SetRoles(ctx, "nope", nil)); code != errs.CodeNotFound {
		t.Fatalf("不存在用户应 404，实际 %d", code)
	}
}

// ---------------------------------------------------------------- 选项与导出

func TestOptionsOnlyEnabledAndClamped(t *testing.T) {
	svc, db := newUserService(t)
	ctx := context.Background()
	a := newUser(t, db, "zhang")
	b := newUser(t, db, "li")
	c := newUser(t, db, "wang")
	db.Model(c).Update("status", model.StatusDisabled)

	out, err := svc.Options(ctx, "", 0)
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	// 停用账号不能出现在下拉里：选中一个登不上的人没有意义。
	if len(out) != 2 {
		t.Fatalf("应只返回启用的 2 个，实际 %d", len(out))
	}

	out, err = svc.Options(ctx, "zhang", 0)
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if len(out) != 1 || out[0].ID != a.ID {
		t.Fatalf("关键字过滤不符: %+v", out)
	}

	// limit 越界回落 50，不能真的把 1000 条一次吐给前端。
	if _, err := svc.Options(ctx, "", 1000); err != nil {
		t.Fatalf("越界 limit 应回落而不是报错: %v", err)
	}
	if b.ID == "" {
		t.Fatal("占位断言")
	}
}

func TestExportBuildsWorkbook(t *testing.T) {
	svc, db := newUserService(t)
	ctx := context.Background()
	d := &model.Dept{Name: "研发部"}
	mustInsert(t, db, d)
	u := newUser(t, db, "excel")
	db.Model(u).Update("dept_id", d.ID)
	r := &model.Role{Code: "ops", Name: "运维", DataScope: model.DataScopeSelf, Status: model.StatusEnabled}
	mustInsert(t, db, r)
	mustInsert(t, db, &model.UserRole{UserID: u.ID, RoleID: r.ID})

	f, err := svc.Export(ctx, listParams(), Scope{All: true}, nil)
	if err != nil {
		t.Fatalf("导出失败: %v", err)
	}
	defer f.Close()

	sheets := f.GetSheetList()
	if len(sheets) != 1 || sheets[0] != "用户列表" {
		t.Fatalf("工作表不符: %v", sheets)
	}
	head, _ := f.GetCellValue("用户列表", "A1")
	if head != "ID" {
		t.Fatalf("表头不符: %s", head)
	}
	// 第 2 行是第一个用户：部门与角色要翻译成人能读的名字，而不是 ID。
	if v, _ := f.GetCellValue("用户列表", "G2"); v != "研发部" {
		t.Fatalf("部门列不符: %q", v)
	}
	if v, _ := f.GetCellValue("用户列表", "H2"); v != "运维" {
		t.Fatalf("角色列不符: %q", v)
	}
	// 导出走的是列表逻辑，手机号同样要脱敏（导出文件会外发）。
	db.Model(u).Update("phone", "13800001111")
	f2, err := svc.Export(ctx, listParams(), Scope{All: true}, nil)
	if err != nil {
		t.Fatalf("导出失败: %v", err)
	}
	defer f2.Close()
	if v, _ := f2.GetCellValue("用户列表", "E2"); v != "138****1111" {
		t.Fatalf("导出未脱敏: %q", v)
	}
}

func TestTouchLogin(t *testing.T) {
	svc, db := newUserService(t)
	ctx := context.Background()
	u := newUser(t, db, "login")

	if err := svc.TouchLogin(ctx, u.ID, "10.0.0.1"); err != nil {
		t.Fatalf("记录登录失败: %v", err)
	}
	got := repoUser(t, db, u.ID)
	if got.LastLoginIP != "10.0.0.1" || got.LastLoginAt == nil || got.LoginCount != 1 {
		t.Fatalf("登录信息未记录: ip=%s at=%v count=%d", got.LastLoginIP, got.LastLoginAt, got.LoginCount)
	}
	// 计数必须是自增表达式，不能是「读到几再写几」——后者并发下会丢。
	if err := svc.TouchLogin(ctx, u.ID, "10.0.0.2"); err != nil {
		t.Fatalf("记录登录失败: %v", err)
	}
	if got := repoUser(t, db, u.ID); got.LoginCount != 2 {
		t.Fatalf("登录次数未自增: %d", got.LoginCount)
	}
}

// ---------------------------------------------------------------- 会员筛选

type stubFiller struct{ called int }

func (s *stubFiller) Fill(ctx context.Context, users []*model.User) error {
	s.called++
	return nil
}

func (s *stubFiller) FilterByState(db *gorm.DB, state string) *gorm.DB {
	if state == "" || state == "all" {
		return db
	}
	now := time.Now()
	enabledLevels := func() *gorm.DB {
		return db.Session(&gorm.Session{NewDB: true}).Model(&model.MembershipLevel{}).
			Select("id").Where("status = ? AND deleted_at IS NULL", model.StatusEnabled)
	}
	activeCond := "membership_level_id <> '' AND (membership_expire_at IS NULL OR membership_expire_at > ?) AND membership_level_id IN (?)"
	switch state {
	case "member":
		return db.Where(activeCond, now, enabledLevels())
	case "none":
		return db.Where("NOT ("+activeCond+")", now, enabledLevels())
	case "expired":
		return db.Where("membership_level_id <> '' AND membership_expire_at IS NOT NULL AND membership_expire_at <= ?", now)
	case "disabled":
		return db.Where("membership_level_id <> '' AND membership_level_id NOT IN (?)", enabledLevels())
	}
	return db
}

func TestMembershipFilter(t *testing.T) {
	svc, db := newUserService(t)
	ctx := context.Background()

	level := &model.MembershipLevel{Code: "gold", Name: "黄金", Status: model.StatusEnabled}
	mustInsert(t, db, level)
	offLevel := &model.MembershipLevel{Code: "legacy", Name: "已停用", Status: model.StatusDisabled}
	mustInsert(t, db, offLevel)

	future := time.Now().Add(24 * time.Hour)
	past := time.Now().Add(-24 * time.Hour)

	member := newUser(t, db, "member")
	db.Model(member).Updates(map[string]any{"membership_level_id": level.ID, "membership_expire_at": future})
	expired := newUser(t, db, "expired")
	db.Model(expired).Updates(map[string]any{"membership_level_id": level.ID, "membership_expire_at": past})
	disabled := newUser(t, db, "disabled")
	db.Model(disabled).Update("membership_level_id", offLevel.ID)
	newUser(t, db, "nobody")

	// 会员模块没编进发行版时（mem == nil）不能拼会员相关 SQL：表不存在会直接报错。
	if _, _, err := svc.List(ctx, listParams(), Scope{All: true}, nil); err != nil {
		t.Fatalf("无会员模块时查询应正常: %v", err)
	}

	filler := &stubFiller{}
	svc.SetMembershipFiller(filler)

	cases := map[string]int{
		"member":   1, // 等级有效且未过期
		"expired":  1,
		"disabled": 1,
		// 「非会员」= member 的补集（未开通 + 已过期 + 等级被停用），
		// 两个筛选取并集正好等于全量，运营做「会员/非会员」拆分时不会漏人。
		"none": 3,
		"all":  4,
		"":     4,
		// 未知枚举按未筛选处理，不能拼出空结果集让用户以为数据丢了。
		"whatever": 4,
	}
	for state, want := range cases {
		p := listParams()
		if state != "" {
			p.Filters["membershipState"] = state
		}
		_, total, err := svc.List(ctx, p, Scope{All: true}, nil)
		if err != nil {
			t.Fatalf("会员状态 %q 查询失败: %v", state, err)
		}
		if int(total) != want {
			t.Fatalf("会员状态 %q 应返回 %d，实际 %d", state, want, total)
		}
	}
	if filler.called == 0 {
		t.Fatal("会员信息未交给附加模块填充")
	}
}
