// Command modlist 列出代码库里全部可装配的模块与依赖关系。
//
// 用法：make modules
//
// 它只读模块注册表，不生成任何文件。产品定义在 internal/distribution/<产品>
// 的导入清单里——那是代码，不是产物，跟着 git 走。
package main

import (
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"

	// 导入 catalog 会触发全部模块注册（默认发行版 + 可选模块），拿到完整依赖图。
	"github.com/MITEZ360/tenon/internal/distribution/catalog"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
)

func main() {
	// -names 只输出模块名（空格分隔），供前端校验脚本比对"这个前端模块在后端
	// 真的存在"。人类可读的表格不适合被脚本解析，所以分成几个输出形态。
	namesOnly := flag.Bool("names", false, "只输出全部可装配模块名（空格分隔）")
	jsonOut := flag.String("json", "", "把模块结构（含菜单与权限点）写成 JSON，供构建期校验；- 表示标准输出")
	root := flag.String("root", ".", "仓库根目录，用于定位 internal/modules 并扫描权限点")
	flag.Parse()

	if *namesOnly {
		names := modulekit.Names()
		sort.Strings(names)
		fmt.Println(strings.Join(names, " "))
		return
	}

	if *jsonOut != "" {
		if err := writeModelJSON(*jsonOut, buildModel(*root)); err != nil {
			fmt.Fprintf(os.Stderr, "导出模块结构失败: %v\n", err)
			os.Exit(1)
		}
		return
	}

	fmt.Println("可装配的模块（* 常驻不可裁剪，+ 默认发行版不含）：")
	optional := map[string]bool{}
	for _, name := range catalog.Optional {
		optional[name] = true
	}

	all := modulekit.All()
	sort.Slice(all, func(i, j int) bool { return all[i].Name < all[j].Name })
	for _, s := range all {
		mark := " "
		switch {
		case s.AlwaysOn:
			mark = "*"
		case optional[s.Name]:
			mark = "+"
		}
		dep := ""
		if len(s.DependsOn) > 0 {
			dep = "  依赖: " + strings.Join(s.DependsOn, " ")
		}
		fmt.Printf("  %s %-14s %s%s\n", mark, s.Name, s.Label, dep)
	}

	fmt.Println()
	fmt.Println("新增产品：复制 internal/distribution/base 为新包，改导入清单，")
	fmt.Println("再加一个 cmd/<产品>/main.go 调用 bootstrap.Main(产品.Name, 产品.Product)。")
}
