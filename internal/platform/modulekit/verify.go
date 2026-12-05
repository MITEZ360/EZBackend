package modulekit

import (
	"fmt"
	"sort"
	"strings"
)

// Verify 校验「本次编译进来的模块集合」自身是否自洽。
//
// 它回答一个问题：这个产品装进来的模块，依赖是否都还在？
// 产品定义就是一份空白导入列表，删错一行、或某个模块新声明了依赖而产品
// 没跟着补，都会在这里被抓住，而不是等到运行期某个 Lookup 拿到 nil。
//
// 它不依赖数据库、不启动服务，因此可以被构建脚本直接调用：
//
//	go run ./cmd/tenon-base -check-modules
func Verify() error {
	specs := All()
	if len(specs) == 0 {
		return fmt.Errorf("没有注册任何模块：检查产品包的空白导入")
	}

	var problems []string
	have := make(map[string]bool, len(specs))
	for _, s := range specs {
		have[s.Name] = true
	}

	for _, s := range specs {
		if s.Pkg == "" {
			problems = append(problems, fmt.Sprintf("模块 %s 未声明 Pkg，发行版与文档无法定位它的代码", s.Name))
		}
		for _, dep := range s.DependsOn {
			if !have[dep] {
				problems = append(problems,
					fmt.Sprintf("模块 %s 依赖 %s，但本产品没有装入 %s", s.Name, dep, dep))
			}
		}
	}

	// 常驻模块缺失说明产品漏装了公开接口的前提，启动后会空指针。
	for _, name := range AlwaysOnNames() {
		if !have[name] {
			problems = append(problems, "常驻模块 "+name+" 未装入")
		}
	}

	if len(problems) == 0 {
		return nil
	}
	sort.Strings(problems)
	return fmt.Errorf("模块依赖闭包不完整：\n  %s", strings.Join(problems, "\n  "))
}
