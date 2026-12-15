package modulekit

import "testing"

func mustPanic(t *testing.T, name string, fn func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Errorf("%s 应 panic", name)
		}
	}()
	fn()
}

func TestRegisterFillsConfigOwnerAndValidates(t *testing.T) {
	// 合法声明：归属模块自动填写。
	Register(Spec{
		Pkg:          "ztest/cfgok",
		Name:         "ztest_cfg_ok",
		ConfigGroups: []ConfigGroup{{Name: "ztestok", Label: "测试"}},
		Configs:      []ConfigItem{{Key: "ztest_cfg_ok.x", Group: "ztestok", Type: "bool", Default: "false"}},
	})
	s, ok := Find("ztest_cfg_ok")
	if !ok || len(s.Configs) != 1 || s.Configs[0].Module != "ztest_cfg_ok" {
		t.Fatalf("注册后应自动填写归属模块，实际 %+v", s.Configs)
	}

	mustPanic(t, "空键配置项", func() {
		Register(Spec{Pkg: "ztest/cfgbad", Name: "ztest_cfg_badkey", Configs: []ConfigItem{{Group: "g", Type: "bool"}}})
	})
	mustPanic(t, "归属写错", func() {
		Register(Spec{Pkg: "ztest/cfgbad", Name: "ztest_cfg_badowner",
			Configs: []ConfigItem{{Key: "ztest_cfg_badowner.x", Group: "g", Type: "bool", Module: "other"}}})
	})
	mustPanic(t, "跨模块键重复", func() {
		Register(Spec{Pkg: "ztest/cfgbad", Name: "ztest_cfg_dup",
			Configs: []ConfigItem{{Key: "ztest_cfg_ok.x", Group: "g", Type: "bool"}}})
	})
	mustPanic(t, "模块内键重复", func() {
		Register(Spec{Pkg: "ztest/cfgbad", Name: "ztest_cfg_dup2",
			Configs: []ConfigItem{
				{Key: "ztest_cfg_dup2.x", Group: "g", Type: "bool"},
				{Key: "ztest_cfg_dup2.x", Group: "g", Type: "bool"},
			}})
	})
	// 校验失败不应把半成品留在注册表里。
	if _, ok := Find("ztest_cfg_badkey"); ok {
		t.Error("校验失败不应注册模块")
	}
	if _, ok := Find("ztest_cfg_dup"); ok {
		t.Error("重复键失败不应注册模块")
	}
}
