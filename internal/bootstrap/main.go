package bootstrap

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	"github.com/MITEZ360/tenon/pkg/version"
)

// Main 是所有产品共用的启动入口。
//
// 每个产品的 cmd/<产品>/main.go 只做两件事：导入自己的模块清单包、
// 把发行版名与产品代码传进来。启动流程（参数、子命令、运行形态、装配、运行）
// 只有这一个实现，产品之间不会各自漂移。
//
// product 是构建期传给前端的同一个标识（如 tenon-base），启动自检用它
// 核对二进制里嵌的前端产物；显示名 distName 仍用于日志。
func Main(distName, product string) {
	var (
		configPath = flag.String("config", "configs/config.yaml", "配置文件路径")
		showVer    = flag.Bool("version", false, "打印版本信息")
		mode       = flag.String("mode", "", "运行形态: mono / gateway / service（覆盖配置文件）")
		printMods  = flag.Bool("print-modules", false, "打印本产品编译进来的模块（空格分隔），供构建脚本裁剪前端")
		checkMods  = flag.Bool("check-modules", false, "只校验模块依赖闭包，不启动服务；有缺失则非零退出")
	)
	flag.Parse()

	// 下面两个开关供构建与 CI 使用：不需要数据库，不启动 HTTP。
	if *printMods {
		fmt.Println(strings.Join(modulekit.Names(), " "))
		return
	}
	if *checkMods {
		if err := modulekit.Verify(); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", distName, err)
			os.Exit(1)
		}
		fmt.Printf("%s 发行版：%d 个模块，依赖闭包完整\n", distName, len(modulekit.All()))
		return
	}

	if *showVer {
		fmt.Printf("%s %s %s (%s %s)\n",
			version.Name, distName, version.Version, version.Commit, version.BuildTime)
		return
	}
	// 运维子命令只需加载配置与数据库，不启动 HTTP 服务与定时任务。
	if args := flag.Args(); len(args) > 0 {
		if _, err := RunCommand(args, *configPath); err != nil {
			fmt.Fprintf(os.Stderr, "命令执行失败: %v\n", err)
			os.Exit(1)
		}
		return
	}
	// -mode 通过环境变量注入，供配置装配阶段读取（装配必须先于运行期覆盖）。
	if *mode != "" {
		switch *mode {
		case "mono", "gateway", "service":
			_ = os.Setenv("TENON_MICRO_MODE", *mode)
		default:
			fmt.Fprintf(os.Stderr, "无效的运行形态: %s（可选 mono / gateway / service）\n", *mode)
			os.Exit(2)
		}
	}
	// 发行版名称与模块集都是编译期决定的，启动时先亮明身份，便于核对跑的是哪个产品。
	fmt.Printf("%s %s %s（配置文件 %s）\n", version.Name, distName, version.Version, *configPath)
	app, err := New(*configPath, product)
	if err != nil {
		fmt.Fprintf(os.Stderr, "启动失败: %v\n", err)
		os.Exit(1)
	}
	if err := app.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "运行失败: %v\n", err)
		os.Exit(1)
	}
}
