// Package base 是 Base 发行版的模块清单，产物是 bin/tenon-base。
//
// 定位：只含后台管理的基础能力——人员、权限、菜单、字典、参数、消息、运维。
// 不含资讯中心、会员、充值、自助注册、开放密钥、集群协同，也不含服务治理
// 三件套（registry / route / govconfig）。
//
// configcenter 保留：它是本进程的运行参数（/ops/config），属于运维控制台，
// 与治理面的 govconfig 不是同一个模块。
package base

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
	_ "github.com/MITEZ360/tenon/internal/modules/routemanage"

	// 消息：站内信与公告的读写通道，基础后台需要。
	_ "github.com/MITEZ360/tenon/internal/modules/message"
)

// Name 是本产品的展示名。
const Name = "Base"

// Product 是本产品的构建标识，构建脚本与前端产物清单使用同一个值。
const Product = "tenon-base"
