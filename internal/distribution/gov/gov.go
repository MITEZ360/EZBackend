// Package gov 是治理面发行版的模块清单，产物是 bin/tenon-gov。
//
// 定位：Base 的后台能力 + 服务治理三件套（注册发现 registry、动态路由 route、
// 治理面配置中心 govconfig）。它是一台可独立运营的服务——Web 控制台、登录
// 鉴权、审计、任务、备份全在，但没有任何业务模块（资讯、会员、充值、工作流）。
//
// routemanage 不装：那是静态路由清单，与动态路由的 route 模块重复且语义更弱。
package gov

import (
	// 常驻模块。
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
	// 配置中心客户端是可选能力：未配置治理控制面时不建连接，服务照常独立运行。
	_ "github.com/MITEZ360/tenon/internal/modules/configclient"
	_ "github.com/MITEZ360/tenon/internal/modules/file"
	_ "github.com/MITEZ360/tenon/internal/modules/job"
	_ "github.com/MITEZ360/tenon/internal/modules/maintenance"
	_ "github.com/MITEZ360/tenon/internal/modules/monitor"
	// 物理机多节点部署靠共享库登记节点、下发重启/配置重载；依赖 configcenter。
	_ "github.com/MITEZ360/tenon/internal/modules/cluster"

	// 消息。
	_ "github.com/MITEZ360/tenon/internal/modules/message"

	// 服务治理三件套。govconfig 声明依赖 registry（要按服务下发），
	// 因此两者必须同时出现。
	_ "github.com/MITEZ360/tenon/internal/modules/govconfig"
	_ "github.com/MITEZ360/tenon/internal/modules/registry"
	_ "github.com/MITEZ360/tenon/internal/modules/route"
)

// Name 是本产品的展示名。
const Name = "Gov"

// Product 是本产品的构建标识，构建脚本与前端产物清单使用同一个值。
const Product = "tenon-gov"
