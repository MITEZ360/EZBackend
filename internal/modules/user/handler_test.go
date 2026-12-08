package user

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/MITEZ360/tenon/internal/apitest"
	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/authn"
	"github.com/MITEZ360/tenon/pkg/errs"
)

// 处理器只做「绑定 + 调服务 + 序列化」，但这一层是接口契约本身：
// 状态码、路径参数名、必填校验错了，前端只会看到 200 + 空数据。

func superIdentity(id string) *authn.Identity {
	return &authn.Identity{UserID: id, Username: "admin", Super: true}
}

func TestHandlerListReturnsPageOfUsers(t *testing.T) {
	svc, db := newUserService(t)
	h := NewHandler(svc)
	u := newUser(t, db, "alice")
	db.Model(u).Update("phone", "13800001111")

	w, env := apitest.CallAs(t, h.List, superIdentity("admin"), http.MethodGet,
		"/users?page=1&page_size=10", "", nil)
	apitest.Expect(t, w, env, http.StatusOK)
	if env.Code != 0 {
		t.Fatalf("业务码应为 0，实际 %d", env.Code)
	}
	var page struct {
		List  []map[string]any `json:"list"`
		Total int64            `json:"total"`
	}
	apitest.Decode(t, env, &page)
	if page.Total != 1 || len(page.List) != 1 {
		t.Fatalf("分页内容不对: total=%d len=%d", page.Total, len(page.List))
	}
	// 字段名与前端约定一致；手机号在列表里必须已脱敏。
	if page.List[0]["username"] != "alice" {
		t.Fatalf("字段名与前端约定不符: %v", page.List[0])
	}
	if page.List[0]["phone"] != "138****1111" {
		t.Fatalf("接口层未脱敏: %v", page.List[0]["phone"])
	}
	// 密码字段永远不能出现在响应里。
	if _, ok := page.List[0]["password"]; ok {
		t.Fatal("响应里带了密码字段")
	}
}

func TestHandlerListWithoutIdentityReturnsNothing(t *testing.T) {
	svc, db := newUserService(t)
	h := NewHandler(svc)
	newUser(t, db, "alice")

	// 没注入主体时范围为空：不能因为「没登录」就退化成全量。
	w, env := apitest.Call(t, h.List, http.MethodGet, "/users", "", nil)
	apitest.Expect(t, w, env, http.StatusOK)
	var page struct {
		List  []map[string]any `json:"list"`
		Total int64            `json:"total"`
	}
	apitest.Decode(t, env, &page)
	if page.Total != 0 || len(page.List) != 0 {
		t.Fatalf("无主体不应返回数据: total=%d", page.Total)
	}
}

func TestHandlerListFiltersByDeptSubtree(t *testing.T) {
	svc, db := newUserService(t)
	h := NewHandler(svc)
	root := &model.Dept{Name: "总部"}
	mustInsert(t, db, root)
	child := &model.Dept{Name: "研发", ParentID: root.ID}
	mustInsert(t, db, child)

	in := newUser(t, db, "inner")
	db.Model(in).Update("dept_id", child.ID)
	out := newUser(t, db, "outer")

	// 传上级部门时要带上全部下级，否则筛「总部」会漏掉研发部的人。
	w, env := apitest.CallAs(t, h.List, superIdentity("admin"), http.MethodGet,
		"/users?deptId="+root.ID, "", nil)
	apitest.Expect(t, w, env, http.StatusOK)
	var page struct {
		List []map[string]any `json:"list"`
	}
	apitest.Decode(t, env, &page)
	if len(page.List) != 1 || page.List[0]["id"] != in.ID {
		t.Fatalf("部门子树筛选不符: %v", page.List)
	}
	_ = out
}

func TestHandlerGet(t *testing.T) {
	svc, db := newUserService(t)
	h := NewHandler(svc)
	u := newUser(t, db, "detail")

	w, env := apitest.CallAs(t, h.Get, superIdentity("admin"), http.MethodGet,
		"/users/"+u.ID, "", apitest.Path(u.ID))
	apitest.Expect(t, w, env, http.StatusOK)
	var got map[string]any
	apitest.Decode(t, env, &got)
	if got["username"] != "detail" {
		t.Fatalf("详情不符: %v", got)
	}

	w, env = apitest.CallAs(t, h.Get, superIdentity("admin"), http.MethodGet,
		"/users/nope", "", apitest.Path("nope"))
	apitest.Expect(t, w, env, http.StatusNotFound)
	if env.Code != errs.CodeNotFound {
		t.Fatalf("业务码应为 404，实际 %d", env.Code)
	}
}

func TestHandlerCreateValidationAndConflict(t *testing.T) {
	svc, _ := newUserService(t)
	h := NewHandler(svc)

	// 缺必填字段（用户名/密码/昵称）时必须在绑定期拦下，不能落到业务层。
	w, env := apitest.Call(t, h.Create, http.MethodPost, "/users",
		`{"username":"","password":"","nickname":""}`, nil)
	apitest.Expect(t, w, env, http.StatusBadRequest)

	body := `{"username":"newu","password":"Passw0rd","nickname":"新人"}`
	w, env = apitest.Call(t, h.Create, http.MethodPost, "/users", body, nil)
	apitest.Expect(t, w, env, http.StatusOK)
	var created struct {
		ID       string `json:"id"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	apitest.Decode(t, env, &created)
	if created.ID == "" || created.Username != "newu" {
		t.Fatalf("创建返回不符: %+v", created)
	}
	// 哈希只在库里，响应体不能带出来。
	if created.Password != "" {
		t.Fatal("响应里带了密码")
	}

	w, env = apitest.Call(t, h.Create, http.MethodPost, "/users", body, nil)
	apitest.Expect(t, w, env, http.StatusConflict)

	// 性别枚举越界要在绑定期拦下。
	w, env = apitest.Call(t, h.Create, http.MethodPost, "/users",
		`{"username":"bad","password":"Passw0rd","nickname":"x","gender":9}`, nil)
	apitest.Expect(t, w, env, http.StatusBadRequest)
}

func TestHandlerCreateUsernameRule(t *testing.T) {
	svc, _ := newUserService(t)
	h := NewHandler(svc)
	// 用户名规则挂在 binding tag 上（username），非法值不该进到库里。
	w, _ := apitest.Call(t, h.Create, http.MethodPost, "/users",
		`{"username":"1bad","password":"Passw0rd","nickname":"x"}`, nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("非法用户名应 400，实际 %d", w.Code)
	}
}

func TestHandlerUpdate(t *testing.T) {
	svc, db := newUserService(t)
	h := NewHandler(svc)
	u := newUser(t, db, "upd")

	w, env := apitest.Call(t, h.Update, http.MethodPut, "/users/"+u.ID,
		`{"nickname":"新昵称"}`, apitest.Path(u.ID))
	apitest.Expect(t, w, env, http.StatusOK)
	if got := repoUser(t, db, u.ID); got.Nickname != "新昵称" {
		t.Fatalf("昵称未更新: %s", got.Nickname)
	}

	// 昵称是必填：清空昵称会让列表里出现一行空白，必须在绑定期拦下。
	w, _ = apitest.Call(t, h.Update, http.MethodPut, "/users/"+u.ID,
		`{"nickname":""}`, apitest.Path(u.ID))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("空昵称应 400，实际 %d", w.Code)
	}

	w, env = apitest.Call(t, h.Update, http.MethodPut, "/users/nope",
		`{"nickname":"x"}`, apitest.Path("nope"))
	apitest.Expect(t, w, env, http.StatusNotFound)
}

func TestHandlerResetPassword(t *testing.T) {
	svc, db := newUserService(t)
	h := NewHandler(svc)
	u := newUser(t, db, "pwd")

	// HTTP 层也有一条长度校验：短于 8 位不进业务层。
	w, _ := apitest.Call(t, h.ResetPassword, http.MethodPut, "/users/"+u.ID+"/password",
		`{"password":"Ab1"}`, apitest.Path(u.ID))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("过短口令应 400，实际 %d", w.Code)
	}

	// 够长但不符合强度策略：由业务层拦下，同样必须是 400 而不是 500。
	w, env := apitest.Call(t, h.ResetPassword, http.MethodPut, "/users/"+u.ID+"/password",
		`{"password":"abcdefgh"}`, apitest.Path(u.ID))
	apitest.Expect(t, w, env, http.StatusBadRequest)

	w, env = apitest.Call(t, h.ResetPassword, http.MethodPut, "/users/"+u.ID+"/password",
		`{"password":"NewPass1"}`, apitest.Path(u.ID))
	apitest.Expect(t, w, env, http.StatusOK)
	if env.Code != 0 {
		t.Fatalf("业务码应为 0，实际 %d", env.Code)
	}
	if !authn.CheckPassword(repoUser(t, db, u.ID).Password, "NewPass1") {
		t.Fatal("新口令未生效")
	}

	w, env = apitest.Call(t, h.ResetPassword, http.MethodPut, "/users/nope/password",
		`{"password":"NewPass1"}`, apitest.Path("nope"))
	apitest.Expect(t, w, env, http.StatusNotFound)
}

func TestHandlerSetStatus(t *testing.T) {
	svc, db := newUserService(t)
	h := NewHandler(svc)
	u := newUser(t, db, "st")

	// 枚举越界在绑定期拦下（oneof=0 1）。
	w, _ := apitest.CallAs(t, h.SetStatus, superIdentity("admin"), http.MethodPut,
		"/users/"+u.ID+"/status", `{"status":7}`, apitest.Path(u.ID))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("非法状态应 400，实际 %d", w.Code)
	}

	w, env := apitest.CallAs(t, h.SetStatus, superIdentity("admin"), http.MethodPut,
		"/users/"+u.ID+"/status", `{"status":0}`, apitest.Path(u.ID))
	apitest.Expect(t, w, env, http.StatusOK)
	if got := repoUser(t, db, u.ID); got.Status != model.StatusDisabled {
		t.Fatalf("状态未更新: %d", got.Status)
	}

	// 禁用自己：服务层应拒绝，接口层要如实返回 400。
	w, env = apitest.CallAs(t, h.SetStatus, superIdentity(u.ID), http.MethodPut,
		"/users/"+u.ID+"/status", `{"status":0}`, apitest.Path(u.ID))
	apitest.Expect(t, w, env, http.StatusBadRequest)
}

func TestHandlerSetRoles(t *testing.T) {
	svc, db := newUserService(t)
	h := NewHandler(svc)
	u := newUser(t, db, "roles")
	r := &model.Role{Code: "ops", Name: "运维", DataScope: model.DataScopeSelf, Status: model.StatusEnabled}
	mustInsert(t, db, r)

	w, env := apitest.Call(t, h.SetRoles, http.MethodPut, "/users/"+u.ID+"/roles",
		`{"roleIds":["`+r.ID+`"]}`, apitest.Path(u.ID))
	apitest.Expect(t, w, env, http.StatusOK)
	var n int64
	db.Model(&model.UserRole{}).Where("user_id = ?", u.ID).Count(&n)
	if n != 1 {
		t.Fatalf("角色未写入: %d", n)
	}
}

func TestHandlerOptions(t *testing.T) {
	svc, db := newUserService(t)
	h := NewHandler(svc)
	newUser(t, db, "opt")
	off := newUser(t, db, "offopt")
	db.Model(off).Update("status", model.StatusDisabled)

	w, env := apitest.Call(t, h.Options, http.MethodGet, "/options/users", "", nil)
	apitest.Expect(t, w, env, http.StatusOK)
	var list []map[string]any
	apitest.Decode(t, env, &list)
	if len(list) != 1 || list[0]["username"] != "opt" {
		t.Fatalf("下拉内容不符: %v", list)
	}
}

func TestHandlerExportReturnsXLSX(t *testing.T) {
	svc, db := newUserService(t)
	h := NewHandler(svc)
	newUser(t, db, "exp")

	w, env := apitest.CallAs(t, h.Export, superIdentity("admin"), http.MethodGet, "/users/export", "", nil)
	apitest.Expect(t, w, env, http.StatusOK)
	ct := w.Header().Get("Content-Type")
	if !strings.Contains(ct, "spreadsheetml") {
		t.Fatalf("Content-Type 不对: %s", ct)
	}
	if !strings.Contains(w.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("缺少下载头: %s", w.Header().Get("Content-Disposition"))
	}
	// xlsx 是 zip 包，必须以 PK 开头；写出空响应时这里会失败。
	if body := w.Body.Bytes(); len(body) < 4 || body[0] != 'P' || body[1] != 'K' {
		t.Fatalf("导出内容不是 xlsx（长度 %d）", len(body))
	}
}

func TestHandlerImportTemplate(t *testing.T) {
	svc, _ := newUserService(t)
	h := NewHandler(svc)

	w, _ := apitest.Call(t, h.ImportTemplate, http.MethodGet, "/imports/users/template", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d", w.Code)
	}
	if body := w.Body.Bytes(); len(body) < 4 || body[0] != 'P' || body[1] != 'K' {
		t.Fatalf("模板不是 xlsx（长度 %d）", len(body))
	}
	if !strings.Contains(w.Header().Get("Content-Disposition"), "user-import-template.xlsx") {
		t.Fatalf("下载文件名不符: %s", w.Header().Get("Content-Disposition"))
	}
}

func TestHandlerImport(t *testing.T) {
	svc, db := newUserService(t)
	h := NewHandler(svc)

	// 先拿模板，再往模板里填两行：一条合法、一条用户名非法。
	f, err := svc.ImportTemplate()
	if err != nil {
		t.Fatalf("生成模板失败: %v", err)
	}
	_ = f.SetCellValue(importSheet, "A2", "import1")
	_ = f.SetCellValue(importSheet, "B2", "导入一号")
	_ = f.SetCellValue(importSheet, "H2", "Passw0rd")
	_ = f.SetCellValue(importSheet, "A3", "1bad")
	_ = f.SetCellValue(importSheet, "B3", "坏行")
	_ = f.SetCellValue(importSheet, "H3", "Passw0rd")
	var buf strings.Builder
	if err := f.Write(&buf); err != nil {
		t.Fatalf("写入模板失败: %v", err)
	}
	_ = f.Close()

	w, env := apitest.CallFile(t, h.Import, "file", "users.xlsx", []byte(buf.String()))
	apitest.Expect(t, w, env, http.StatusOK)
	var res ImportResult
	apitest.Decode(t, env, &res)
	if res.Total != 2 || res.Success != 1 || res.Failed != 1 {
		t.Fatalf("导入结果不符: %+v", res)
	}
	if len(res.Errors) != 1 || res.Errors[0].Row != 3 {
		t.Fatalf("失败明细不符: %+v", res.Errors)
	}
	if _, err := svc.Get(context.Background(), mustFindID(t, db, "import1")); err != nil {
		t.Fatalf("成功的行未落库: %v", err)
	}

	// 不带文件时给 400，而不是 500 或空 200。
	w, env = apitest.Call(t, h.Import, http.MethodPost, "/imports/users", "", nil)
	apitest.Expect(t, w, env, http.StatusBadRequest)
}

func TestHandlerBatchDelete(t *testing.T) {
	svc, db := newUserService(t)
	h := NewHandler(svc)
	a := newUser(t, db, "d1")
	b := newUser(t, db, "d2")
	admin := newUser(t, db, "admin")

	// 内置管理员与不存在/当前账号都会被跳过，接口要如实返回 deleted/skipped。
	body, _ := json.Marshal(map[string]any{"ids": []string{a.ID, b.ID, admin.ID, "nope"}})
	w, env := apitest.CallAs(t, h.BatchDelete, superIdentity("operator"), http.MethodPost,
		"/users/batch-delete", string(body), nil)
	apitest.Expect(t, w, env, http.StatusOK)
	var res struct {
		Deleted int      `json:"deleted"`
		Skipped []string `json:"skipped"`
	}
	apitest.Decode(t, env, &res)
	if res.Deleted != 2 || len(res.Skipped) != 2 {
		t.Fatalf("批量删除结果不符: %+v", res)
	}
	if _, err := svc.Get(context.Background(), admin.ID); err != nil {
		t.Fatalf("内置管理员被删了: %v", err)
	}

	// 空数组在绑定期就要拦下（min=1），否则会静默返回 deleted=0。
	w, _ = apitest.CallAs(t, h.BatchDelete, superIdentity("operator"), http.MethodPost,
		"/users/batch-delete", `{"ids":[]}`, nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("空 ID 列表应 400，实际 %d", w.Code)
	}
}

var _ = gin.TestMode

// mustFindID 按用户名取 ID：导入接口只返回计数，落库结果得自己回查。
func mustFindID(t *testing.T, db *gorm.DB, username string) string {
	t.Helper()
	var u model.User
	if err := db.First(&u, "username = ?", username).Error; err != nil {
		t.Fatalf("回查用户 %s 失败: %v", username, err)
	}
	return u.ID
}
