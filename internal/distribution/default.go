//go:build !profile

// Package distribution 是发行版的模块清单。
//
// 本文件是「默认发行版」：不带构建标签的构建（make build）走这里，
// 收录一个通用后台该有的东西——登录、RBAC、组织、运维控制台，
// 以及消息、会员、API 密钥、内容资讯这类通用业务能力。
//
// 真正按场景裁剪的模块（自助注册、充值）不在默认清单里，需要时显式组装：
//
//	make dist MODULES="user cnauth"
//
// 那会生成 profile.go（profile 构建标签），与本文件的 !profile 互斥，
// 因此同一份源码可以产出多个发行版，互不干扰。预置组合见 Makefile 的
// dist-base / dist-gov / dist-content。
//
// 增删模块在这两个清单里都只是一行空白导入：空白导入触发各模块 module.go
// 里的 init()，注册自己的声明与装配函数。其余代码——装配、路由、建表、
// 菜单、定时任务、配置中心——都只依赖 modulekit 的注册结果，不认识具体模块。
// 没有导入的模块不会进入二进制：不存在的代码谈不上"关掉"，比运行期开关
// 更彻底，也更省体积。
package distribution

import (
	// 常驻模块：公开接口依赖，不可裁剪。全部发行版都必须保留。
	_ "github.com/MITEZ360/tenon/internal/modules/auth"
	_ "github.com/MITEZ360/tenon/internal/modules/menu"
	_ "github.com/MITEZ360/tenon/internal/modules/system"

	// 后台管理基础能力。
	_ "github.com/MITEZ360/tenon/internal/modules/dashboard"
	_ "github.com/MITEZ360/tenon/internal/modules/dept"
	_ "github.com/MITEZ360/tenon/internal/modules/role"
	_ "github.com/MITEZ360/tenon/internal/modules/user"

	// 运维控制台。
	_ "github.com/MITEZ360/tenon/internal/modules/audit"
	_ "github.com/MITEZ360/tenon/internal/modules/cacheadmin"
	_ "github.com/MITEZ360/tenon/internal/modules/configcenter"
	_ "github.com/MITEZ360/tenon/internal/modules/file"
	_ "github.com/MITEZ360/tenon/internal/modules/job"
	_ "github.com/MITEZ360/tenon/internal/modules/maintenance"
	_ "github.com/MITEZ360/tenon/internal/modules/monitor"
	_ "github.com/MITEZ360/tenon/internal/modules/routemanage"

	// 集群协同，依赖配置中心。
	_ "github.com/MITEZ360/tenon/internal/modules/cluster"

	// 服务治理：服务目录、实例健康、动态路由与配置中心。
	// 配置中心在 govconfig（不是 configcenter）——后者只管本进程的运行参数，
	// 前者管给业务读取、按服务下发的配置，两者属于不同的发行版开关。
	_ "github.com/MITEZ360/tenon/internal/modules/registry"
	_ "github.com/MITEZ360/tenon/internal/modules/route"
	_ "github.com/MITEZ360/tenon/internal/modules/govconfig"

	// 通用业务能力：与具体行业无关，默认保留。
	_ "github.com/MITEZ360/tenon/internal/modules/apikey"
	_ "github.com/MITEZ360/tenon/internal/modules/flow"
	_ "github.com/MITEZ360/tenon/internal/modules/membership"
	_ "github.com/MITEZ360/tenon/internal/modules/message"

	// 内容资讯：默认版带上，它是完整发行版的一部分。
	// 只做内容的中台用 make dist-content 单独组装——那样会员、充值、
	// 工作流、集群都不会进二进制。资讯依赖 apikey（开放接口鉴权）与 job。
	_ "github.com/MITEZ360/tenon/internal/modules/news"
)

// Name 是当前发行版的名称。默认发行版（make build）叫 Default，
// 定制发行版由 distgen -name 写进 profile.go，二者构建标签互斥。
const Name = "Default"
