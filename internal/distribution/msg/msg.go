// Package msg 是消息管理发行版的模块清单，产物是 bin/tenon-msg。
//
// 定位：独立运行的消息与内容中台——外部爬虫通过开放接口推送消息，端侧
// 应用通过开放读接口拉取；带用户自助注册（邮箱）、会员等级与充值、以及
// 后台管理基础能力。单二进制 + SQLite 即可跑，不依赖治理面/网关/Redis。
//
// 这是仓库里唯一的「内容 + 用户运营」发行版（原 content 发行版已并入）：
// Base 后台能力 + news/apikey + cnauth（注册）+ membership（会员等级）+
// recharge（充值），并在 news 开放读接口上支持会员高级内容控制。
// 只做内容中台时关闭 cn.register_enabled 等注册开关即可。
// 不含工作流、集群协同、服务治理三件套。
package msg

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

	// 消息与用户运营：站内信、自助注册、会员等级与充值。
	_ "github.com/MITEZ360/tenon/internal/modules/cnauth"
	_ "github.com/MITEZ360/tenon/internal/modules/membership"
	_ "github.com/MITEZ360/tenon/internal/modules/message"
	_ "github.com/MITEZ360/tenon/internal/modules/recharge"

	// 内容中台本体：开放接口鉴权 + 资讯/消息模型。
	_ "github.com/MITEZ360/tenon/internal/modules/apikey"
	_ "github.com/MITEZ360/tenon/internal/modules/news"
)

// Name 是本产品的展示名。
const Name = "Msg"

// Product 是本产品的构建标识，构建脚本与前端产物清单使用同一个值。
const Product = "tenon-msg"
