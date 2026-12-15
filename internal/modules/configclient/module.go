// Package configclient 把配置中心客户端 SDK 接入 Tenon 的模块体系。
//
// 定位是可选模块：编进发行版并被启用时，服务通过框架的治理订阅通道接收
// 配置中心下发的配置（按命名空间与作用域过滤），供业务模块通过服务契约读取；
// 不启用它（或发行版没导入）时，服务只依赖本地配置文件与运行参数，可以独立运行。
//
// 它只提供能力，不挂菜单也不挂接口：没有配置中心也要能跑的服务不该因为
// 多了一个后台页面而被要求接入治理面。
package configclient

import (
	"strings"

	"go.uber.org/zap"

	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	sdk "github.com/MITEZ360/tenon/pkg/configclient"
)

// 编译期确认 SDK 实现满足模块契约。
var _ modulekit.ConfigClient = (*sdk.Client)(nil)

func init() {
	modulekit.Register(modulekit.Spec{
		Pkg:   "github.com/MITEZ360/tenon/internal/modules/configclient",
		Name:  "configclient",
		Label: "配置中心客户端",
		Desc:  "接入治理面配置中心，按命名空间读取业务配置并热更新；不启用或未配置控制面时服务仍可独立运行",
		Setup: setup,
	})
}

func setup(c *modulekit.Context) error {
	cli := sdk.New(sdk.Config{
		Service: c.Config.GovServiceName(),
		Env:     c.Config.App.Env,
		Logger:  c.Log,
	})
	// 无论是否真的接入配置中心都提供服务，消费方（业务模块）可以按默认值
	// 读取：未接入时 Value 永远返回 fallback，独立运行不需要分支处理。
	c.Provide(modulekit.TokenConfigClient, cli)

	if !c.Config.Gov.Enabled || strings.TrimSpace(c.Config.Gov.ControlURL) == "" {
		c.Log.Info("配置中心客户端未接入（未配置 gov.control_url，服务使用本地配置独立运行）")
		return nil
	}
	hub, ok := modulekit.Optional[modulekit.SnapshotHub](c, modulekit.TokenGovSnapshots)
	if !ok {
		c.Log.Warn("配置中心客户端缺少治理快照通道，暂时无法接收下发配置")
		return nil
	}
	c.OnStop(hub.Subscribe(cli.ApplySnapshot))
	c.Log.Info("配置中心客户端已接入", zap.String("service", c.Config.GovServiceName()))
	return nil
}
