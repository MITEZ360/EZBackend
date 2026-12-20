package configcenter

import (
	"testing"

	"github.com/MITEZ360/tenon/internal/platform/modulekit"
)

// 配置项跟着模块走：模块在 Spec 里自报分组与项，未编进发行版的模块
// 其配置项不出现；内置项不受模块过滤影响。
func TestModuleScopedItemsFollowDistribution(t *testing.T) {
	if available(Item{Module: "ztest_not_loaded"}) {
		t.Error("未注册模块的配置项应隐藏")
	}
	if !available(Item{}) {
		t.Error("内置配置项不应受模块过滤影响")
	}
	if got := len(itemsOf("cn")); got != 0 {
		t.Errorf("cnauth 未注册时 cn 分组应整组隐藏，实际仍有 %d 项", got)
	}
	if got := len(itemsOf("basic")); got == 0 {
		t.Error("基础分组不能被模块过滤误伤")
	}

	if _, ok := modulekit.Find("ztest_cfgmod"); !ok {
		modulekit.Register(modulekit.Spec{
			Pkg:   "ztest/cfgmod",
			Name:  "ztest_cfgmod",
			Label: "测试配置模块",
			ConfigGroups: []modulekit.ConfigGroup{
				{Name: "ztestcfg", Label: "测试分组", Desc: "声明式配置测试", Order: 950},
			},
			Configs: []modulekit.ConfigItem{
				// 用真实存在的配置键，避免和其它对账测试冲突。
				{Key: "redis.addr", Group: "ztestcfg", Name: "缓存地址", Type: "string", Default: "", Hot: true},
			},
		})
	}
	it, ok := itemIndex()["redis.addr"]
	if !ok {
		t.Fatal("模块声明的运行参数未合并进清单")
	}
	if it.Module != "ztest_cfgmod" {
		t.Fatalf("归属模块应由注册表自动填写，实际 %q", it.Module)
	}
	if !available(it) {
		t.Error("已注册模块的配置项应展示")
	}
	if got := len(itemsOf("ztestcfg")); got != 1 {
		t.Errorf("测试分组应有 1 项，实际 %d", got)
	}
	// 模块分组按 Order 合并进内置分组序列。
	groups := allGroups()
	if groups[len(groups)-1].Name != "ztestcfg" {
		t.Errorf("模块分组应按 Order 排到末尾，实际末尾 %s", groups[len(groups)-1].Name)
	}
	if err := validateSchema(); err != nil {
		t.Fatalf("声明完整的运行参数清单不应校验失败: %v", err)
	}
}

// 声明漂移（缺分组、重复键、重复组、缺类型、空键）由启动校验统一拦截。
func TestValidateSchemaRejectsDrift(t *testing.T) {
	core := []modulekit.ConfigGroup{{Name: "core", Label: "内置", Order: 10}}
	good := Item{Key: "app.name", Group: "core", Type: "string"}
	specs := []modulekit.Spec{{
		Name:         "alpha",
		ConfigGroups: []modulekit.ConfigGroup{{Name: "alpha"}, {Name: "core"}},
	}}
	if err := validateSchemaOf(core, specs, []Item{good}); err == nil {
		t.Fatal("模块分组与内置分组重名应报错")
	}
	specs = []modulekit.Spec{{Name: "alpha", ConfigGroups: []modulekit.ConfigGroup{{Name: "alpha"}}}}
	if err := validateSchemaOf(core, specs, []Item{good, good}); err == nil {
		t.Fatal("重复键应报错")
	}
	if err := validateSchemaOf(core, specs, []Item{{Key: "x.y", Group: "nope", Type: "string"}}); err == nil {
		t.Fatal("引用未声明分组应报错")
	}
	if err := validateSchemaOf(core, specs, []Item{{Key: "x.y", Type: "string"}}); err == nil {
		t.Fatal("缺少分组应报错")
	}
	if err := validateSchemaOf(core, specs, []Item{{Key: "x.y", Group: "core"}}); err == nil {
		t.Fatal("缺少类型应报错")
	}
	if err := validateSchemaOf(core, specs, []Item{{Key: "", Group: "core", Type: "string"}}); err == nil {
		t.Fatal("空键应报错")
	}
	if err := validateSchemaOf(core, specs, []Item{{Key: "x.y", Group: "alpha", Type: "string"}}); err != nil {
		t.Fatalf("合法声明不应报错: %v", err)
	}
}

func TestSystemIconConfigItem(t *testing.T) {
	it, ok := itemIndex()["app.icon"]
	if !ok {
		t.Fatal("运行参数应声明 app.icon 系统图标")
	}
	if it.Group != "basic" || it.Type != "string" || !it.Hot || it.Restart {
		t.Fatalf("系统图标应为 basic 组的热生效 string 项: %+v", it)
	}
}
