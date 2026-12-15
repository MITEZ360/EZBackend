package configcenter

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/MITEZ360/tenon/internal/platform/config"
)

// 配置键在 config 结构体与本包清单里各写一份：结构体决定"读哪个值"，
// 清单决定"管理端能改什么、怎么展示"。键名漂移不会编译失败，只会在运行时
// 表现为"保存成功但没生效"，所以用反射把两边对账。
func TestSchemaKeysExistInConfig(t *testing.T) {
	known := map[string]bool{}
	collectConfigKeys(reflect.TypeOf(config.Config{}), "", known)

	for _, it := range allItems() {
		// modules.enabled 在装配阶段由框架直接读原始配置，不落在 Config 结构体上。
		if it.Key == KeyModules {
			continue
		}
		if !known[it.Key] {
			t.Errorf("配置项 %q 在 config.Config 中不存在（键名漂移？），它会被保存但读不到", it.Key)
		}
	}
}

// collectConfigKeys 收集结构体上 mapstructure 标签组成的点分路径。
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
