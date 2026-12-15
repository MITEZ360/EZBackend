// Package content 是内容资讯发行版的模块清单，产物是 bin/tenon-content。
//
// 定位是"上游只管推、下游只管查"的内容中台：写入口是开放接口的批量推送
// （幂等、去重、可订正），读出口是游标分页的查询（只返回已上架内容）。
//
// apikey 必须装——推送与查询都靠它发 scope，没有密钥这套接口不会挂载。
// routemanage 装上，运维仍需要看静态路由清单。不含服务治理三件套。
package content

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

	// 消息。
	_ "github.com/MITEZ360/tenon/internal/modules/message"

	// 内容中台本体：开放接口鉴权 + 资讯中心。
	_ "github.com/MITEZ360/tenon/internal/modules/apikey"
	_ "github.com/MITEZ360/tenon/internal/modules/news"
)

// Name 是本产品的展示名。
const Name = "Content"

// Product 是本产品的构建标识，构建脚本与前端产物清单使用同一个值。
const Product = "tenon-content"
