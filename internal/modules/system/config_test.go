package system

import (
	"context"
	"errors"
	"testing"

	"gorm.io/gorm"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/pkg/errs"
	"github.com/MITEZ360/tenon/pkg/query"
)

func TestEnsureBuiltinsSeedsAndPreservesValue(t *testing.T) {
	svc, db := newThemeService(t)
	ctx := context.Background()
	if err := svc.EnsureBuiltins(ctx); err != nil {
		t.Fatalf("补齐内置参数失败: %v", err)
	}
	// 每个内置定义都应落表，包括默认启用的 profile 开关。
	for _, b := range builtinConfigs {
		var row model.SysConfig
		if err := db.First(&row, "config_key = ?", b.Key).Error; err != nil {
			t.Fatalf("内置参数 %s 未补齐: %v", b.Key, err)
		}
		if row.Type != NormalizeConfigType(b.Type) {
			t.Errorf("%s 类型 = %q, want %q", b.Key, row.Type, NormalizeConfigType(b.Type))
		}
	}
	// 修改值后再次启动补齐：不能把管理员改过的值冲回默认。
	if err := svc.Update(ctx, idOfKey(t, db, "site.name"), &Input{
		Key: "site.name", Value: "My Site", Name: "站点名称", Group: "basic",
		Public: true, Remark: "显示在浏览器标题、登录页与侧边栏", Type: ConfigTypeString,
	}); err != nil {
		t.Fatalf("修改内置参数失败: %v", err)
	}
	if err := svc.EnsureBuiltins(ctx); err != nil {
		t.Fatal(err)
	}
	var got model.SysConfig
	if err := db.First(&got, "config_key = ?", "site.name").Error; err != nil {
		t.Fatal(err)
	}
	if got.Value != "My Site" {
		t.Fatalf("补齐不应覆盖已有值，实际 %q", got.Value)
	}
}

func TestBuiltinConfigProtected(t *testing.T) {
	svc, db := newThemeService(t)
	ctx := context.Background()
	if err := svc.EnsureBuiltins(ctx); err != nil {
		t.Fatal(err)
	}
	id := idOfKey(t, db, "site.copyright")

	// 不能删除。
	wantCode(t, svc.Delete(ctx, id), errs.CodeForbidden)
	// 不能按键重复新增。
	_, err := svc.Create(ctx, &Input{Key: "site.copyright", Name: "x", Value: "y", Type: ConfigTypeString})
	wantCode(t, err, errs.CodeConflict)
	// 不能改名 / 改分组 / 改属性，只能改值。
	wantCode(t, svc.Update(ctx, id, &Input{
		Key: "site.copyright", Value: "© 2027", Name: "改名", Group: "basic", Public: true, Type: ConfigTypeString,
	}), errs.CodeForbidden)
	if err := svc.Update(ctx, id, &Input{
		Key: "site.copyright", Value: "© 2027", Name: "版权信息", Group: "basic", Public: true, Type: ConfigTypeString,
	}); err != nil {
		t.Fatalf("只改值应成功: %v", err)
	}
	var got model.SysConfig
	if err := db.First(&got, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	if got.Value != "© 2027" || got.Name != "版权信息" {
		t.Fatalf("内置参数更新结果不符: %+v", got)
	}
	// List 要带出 builtin 标记与类型，供前端禁用删除/改名。
	list, _, err := svc.List(ctx, &query.Params{Page: 1, PageSize: 50})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, row := range list {
		if row.Key == "site.copyright" {
			found = row.Builtin && row.Type == ConfigTypeString && !row.Encrypted
		}
	}
	if !found {
		t.Fatal("列表未标记内置参数或类型不对")
	}
}

func TestTypedValueValidation(t *testing.T) {
	svc, db := newThemeService(t)
	ctx := context.Background()
	if err := svc.EnsureBuiltins(ctx); err != nil {
		t.Fatal(err)
	}

	// 内置整型参数：非数字、越界都拒绝。
	intID := idOfKey(t, db, "security.password.min_len")
	wantCode(t, svc.Update(ctx, intID, &Input{
		Key: "security.password.min_len", Value: "abc", Name: "密码最小长度", Group: "security", Type: ConfigTypeInt,
	}), errs.CodeBadRequest)
	if err := svc.Update(ctx, intID, &Input{
		Key: "security.password.min_len", Value: "10", Name: "密码最小长度", Group: "security", Type: ConfigTypeInt,
	}); err != nil {
		t.Fatal(err)
	}
	// 内置布尔参数只接受 true/false。
	boolID := idOfKey(t, db, "profile.nickname_editable")
	wantCode(t, svc.Update(ctx, boolID, &Input{
		Key: "profile.nickname_editable", Value: "yes", Name: "允许修改昵称", Group: "profile", Remark: "关闭后个人中心不能修改昵称，管理员接口不受影响", Type: ConfigTypeBool,
	}), errs.CodeBadRequest)
	if err := svc.Update(ctx, boolID, &Input{
		Key: "profile.nickname_editable", Value: "false", Name: "允许修改昵称", Group: "profile", Remark: "关闭后个人中心不能修改昵称，管理员接口不受影响", Type: ConfigTypeBool,
	}); err != nil {
		t.Fatal(err)
	}

	// 自定义参数：布尔、下拉、整数、主题均按类型校验并规范化。
	_, err := svc.Create(ctx, &Input{Key: "demo.bool", Name: "开关", Value: "on", Type: ConfigTypeBool})
	wantCode(t, err, errs.CodeBadRequest)
	if _, err := svc.Create(ctx, &Input{Key: "demo.bool", Name: "开关", Value: "TRUE", Type: ConfigTypeBool}); err != nil {
		t.Fatalf("布尔规范化失败: %v", err)
	}
	_, err = svc.Create(ctx, &Input{Key: "demo.mode", Name: "模式", Value: "a", Type: ConfigTypeSelect})
	wantCode(t, err, errs.CodeBadRequest)
	_, err = svc.Create(ctx, &Input{Key: "demo.mode", Name: "模式", Value: "c", Type: ConfigTypeSelect, Options: []string{"a", "b"}})
	wantCode(t, err, errs.CodeBadRequest)
	mode, err := svc.Create(ctx, &Input{Key: "demo.mode", Name: "模式", Value: "b", Type: ConfigTypeSelect, Options: []string{"a", "b", "a"}})
	if err != nil {
		t.Fatalf("下拉参数创建失败: %v", err)
	}
	if len(mode.Options) != 2 || mode.Type != ConfigTypeSelect {
		t.Fatalf("候选项应去重且类型保留: %+v", mode)
	}
	// 自定义参数允许删除。
	if err := svc.Delete(ctx, mode.ID); err != nil {
		t.Fatalf("自定义参数应可删除: %v", err)
	}
}

func TestConfigReaderInvalidatesCache(t *testing.T) {
	svc, db := newThemeService(t)
	ctx := context.Background()
	if err := svc.EnsureBuiltins(ctx); err != nil {
		t.Fatal(err)
	}
	if v, ok := svc.Get(ctx, "site.name"); !ok || v == "" {
		t.Fatalf("读取内置参数失败: %q ok=%v", v, ok)
	}
	id := idOfKey(t, db, "site.name")
	if err := svc.Update(ctx, id, &Input{
		Key: "site.name", Value: "Renamed Site", Name: "站点名称", Group: "basic",
		Public: true, Remark: "显示在浏览器标题、登录页与侧边栏", Type: ConfigTypeString,
	}); err != nil {
		t.Fatal(err)
	}
	if v, ok := svc.Get(ctx, "site.name"); !ok || v != "Renamed Site" {
		t.Fatalf("更新后应读到新值，实际 %q ok=%v", v, ok)
	}
	if _, ok := svc.Get(ctx, "missing.key"); ok {
		t.Fatal("不存在的键不应命中")
	}
}

func idOfKey(t *testing.T, db *gorm.DB, key string) string {
	t.Helper()
	var row model.SysConfig
	res := db.First(&row, "config_key = ?", key)
	if res.Error != nil {
		t.Fatalf("读取参数 %s 失败: %v", key, res.Error)
	}
	return row.ID
}

func wantCode(t *testing.T, err error, code int) {
	t.Helper()
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != code {
		t.Fatalf("错误码 = %v，期望 %d（err=%v）", e, code, err)
	}
}
