// Package tenon 是默认发行版的模块清单，产物是 bin/tenon。
//
// 产品定义就是这份空白导入列表：删一行即少一个模块，被删的模块连代码都不
// 进二进制（不是运行期关掉）。新增产品照此形状建一个同级包，再加一个
// cmd/<产品>/main.go 调用 bootstrap.Main。
//
// 收录范围：登录、RBAC、组织、运维控制台，以及消息、会员、开放密钥、
// 内容资讯、服务治理这类通用业务能力。真正的可选业务（自助注册 cnauth、
// 充值 recharge）不在其中——需要时按 base/gov/content 的方式另建产品包。
package tenon

import (
	// 常驻模块：公开接口（登录、公开配置、字典、公告）依赖，不可裁剪。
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

	// 集群协同，依赖配置中心。
	_ "github.com/MITEZ360/tenon/internal/modules/cluster"

	// 服务治理：服务目录、实例健康、动态路由与治理面配置中心。
	// 注意 govconfig 与 configcenter 是两个模块：后者只管本进程运行参数。
	_ "github.com/MITEZ360/tenon/internal/modules/govconfig"
	_ "github.com/MITEZ360/tenon/internal/modules/registry"
	_ "github.com/MITEZ360/tenon/internal/modules/route"

	// 通用业务能力。
	_ "github.com/MITEZ360/tenon/internal/modules/apikey"
	_ "github.com/MITEZ360/tenon/internal/modules/flow"
	_ "github.com/MITEZ360/tenon/internal/modules/membership"
	_ "github.com/MITEZ360/tenon/internal/modules/message"

	// 内容资讯：依赖 apikey（开放接口鉴权）与 job。
	_ "github.com/MITEZ360/tenon/internal/modules/news"
)

// Name 是本产品的展示名，出现在启动横幅与 -version 输出里。
const Name = "Default"

// Product 是本产品的构建标识，构建脚本与前端产物清单使用同一个值。
const Product = "tenon"
