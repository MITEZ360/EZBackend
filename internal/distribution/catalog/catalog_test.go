package catalog

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
)

// catalog 是生成器的数据源。可选模块必须在这里可见，否则
// make dist MODULES="news" 会报"未知模块"——模块等于被悄悄删掉了。
func TestOptionalModulesRegistered(t *testing.T) {
	if len(Optional) == 0 {
		t.Fatal("可选模块清单不应为空")
	}
	for _, name := range Optional {
		if _, ok := modulekit.Find(name); !ok {
			t.Errorf("可选模块 %s 未注册：检查 catalog/catalog.go 的空白导入", name)
		}
	}
}

func TestNewsAssemblable(t *testing.T) {
	spec, ok := modulekit.Find("news")
	if !ok {
		t.Fatal("资讯中心必须能被组装：catalog 应导入 internal/modules/news")
	}
	if spec.AlwaysOn {
		t.Error("资讯中心是可选模块，不能标记为常驻")
	}
	if spec.Pkg == "" {
		t.Error("模块必须声明 Pkg，否则生成器无法把它翻译成导入清单")
	}
}

// 国内能力（注册/短信登录、会员充值）同样是可选模块：
// 默认版不装，但组装时必须能算出它们的依赖闭包。
func TestCNModulesAssemblable(t *testing.T) {
	deps := map[string]string{"cnauth": "auth", "recharge": "membership"}
	for name, dep := range deps {
		spec, ok := modulekit.Find(name)
		if !ok {
			t.Fatalf("%s 未注册：catalog 应导入对应包", name)
		}
		if spec.AlwaysOn {
			t.Errorf("%s 是可选模块，不能标记为常驻", name)
		}
		if spec.Pkg == "" {
			t.Errorf("%s 未声明 Pkg，生成器无法翻译成导入清单", name)
		}
		found := false
		for _, d := range spec.DependsOn {
			if d == dep {
				found = true
			}
		}
		if !found {
			t.Errorf("%s 应声明依赖 %s，否则单独组装时装配顺序与服务查找会失败", name, dep)
		}
	}
}

// 模块自报的运行参数键必须与 config.Config 的字段路径一致：声明写错键名
// 编译与注册都不会报错，只会在管理端保存后读不到。catalog 导入了全部模块，
// 因此这里能覆盖默认发行版之外的自选模块。
func TestModuleConfigKeysExistInConfig(t *testing.T) {
	known := map[string]bool{}
	collectConfigKeys(reflect.TypeOf(config.Config{}), "", known)

	seen := map[string]string{}
	for _, s := range modulekit.All() {
		for _, it := range s.Configs {
			if it.Module != s.Name {
				t.Errorf("模块 %s 的配置项 %s 归属为 %q", s.Name, it.Key, it.Module)
			}
			if !known[it.Key] {
				t.Errorf("模块 %s 声明的配置项 %q 在 config.Config 中不存在", s.Name, it.Key)
			}
			if prev, ok := seen[it.Key]; ok {
				t.Errorf("配置项 %s 被 %s 与 %s 重复声明", it.Key, prev, s.Name)
			}
			seen[it.Key] = s.Name
			if it.Type == "" || it.Group == "" || it.Name == "" {
				t.Errorf("模块 %s 的配置项 %s 缺少类型/分组/名称", s.Name, it.Key)
			}
		}
		for _, g := range s.ConfigGroups {
			if g.Name == "" || g.Label == "" {
				t.Errorf("模块 %s 的分组缺少名称或标题", s.Name)
			}
		}
	}
	// 确认迁入模块的声明确实被收集到，避免注册表意外为空时测试空转。
	for _, key := range []string{"news.retention_days", "backup.enabled", "cluster.heartbeat", "cn.code_ttl", "payment.enabled"} {
		if _, ok := seen[key]; !ok {
			t.Errorf("模块声明的配置项 %s 未出现在注册表中", key)
		}
	}
}

func collectConfigKeys(typ reflect.Type, prefix string, out map[string]bool) {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct || typ == reflect.TypeOf(time.Time{}) {
		return
	}
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		if !f.IsExported() {
			continue
		}
		name := f.Tag.Get("mapstructure")
		if name == "" || name == "-" {
			name = strings.ToLower(f.Name)
		}
		if idx := strings.IndexByte(name, ','); idx >= 0 {
			name = name[:idx]
		}
		path := name
		if prefix != "" {
			path = prefix + "." + name
		}
		out[path] = true
		collectConfigKeys(f.Type, path, out)
	}
}
