package govconfig

import (
	"context"

	"go.uber.org/zap"

	"github.com/MITEZ360/tenon/internal/govserver"
	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	"github.com/MITEZ360/tenon/internal/platform/routekit"
	"github.com/MITEZ360/tenon/pkg/configclient"
	"github.com/MITEZ360/tenon/pkg/gov"
)

// 配置中心（治理面）：按命名空间管理业务配置，发布后由数据面按版本增量拉取。
//
// 与 configcenter（运行参数）分成两个模块，因为它们服务的是两种完全不同的
// 场景：那边改的是**本进程**的配置，装不装都只影响自己；这边改的是**给别人
// 读**的配置，前提是这套系统里存在服务与实例。放在同一个模块里，基础版就会
// 凭空多出一个"治理面 → 配置中心"，点开却发现服务维度是空的。
//
// 模块名与前端 web/src/modules/govconfig 一致，两边同一份清单。
func init() {
	modulekit.Register(modulekit.Spec{
		Pkg:   "github.com/MITEZ360/tenon/internal/modules/govconfig",
		Name:  "govconfig",
		Label: "配置中心",
		Desc:  "按命名空间管理业务配置并发布，数据面按版本增量拉取；密钥类配置加密存储",
		// 配置项可以按服务、按实例下发，这两级作用域直接查服务目录。
		// 硬依赖而不是"有就用、没有就降级"：缺了服务目录，页面上的服务下拉
		// 永远是空的，用户只会以为功能坏了。
		DependsOn: []string{"registry"},
		Models: []any{
			&model.GovConfigNamespace{}, &model.GovConfigItem{}, &model.GovRelease{},
		},
		Menus: []modulekit.Menu{
			modulekit.DirGov,
			{ID: "m_gov_config", Parent: "m_gov", Name: "配置中心", Type: model.MenuPage,
				Path: "/gov/config", Icon: "sliders", Perm: "configcenter:config:list", Sort: 4},
			{ID: "m_gov_config_update", Parent: "m_gov_config", Name: "编辑配置", Type: model.MenuButton, Perm: "configcenter:config:update"},
			{ID: "m_gov_config_publish", Parent: "m_gov_config", Name: "发布配置", Type: model.MenuButton, Perm: "configcenter:config:publish"},
			{ID: "m_gov_config_rollback", Parent: "m_gov_config", Name: "回滚配置", Type: model.MenuButton, Perm: "configcenter:config:rollback"},
		},
		Setup: setup,
	})
}

func setup(c *modulekit.Context) error {
	// govserver 由 bootstrap 装配，不是业务模块，取不到时降级为"不广播版本"。
	govSrv, _ := modulekit.Need[*govserver.Server](c, modulekit.TokenGovServer)
	store := NewConfigStore(c.DB, c.Log, govSrv)
	c.Provide(modulekit.TokenGovConfigStore, store)
	// 预建运行参数命名空间：各项目共用这一个命名空间下发运行参数覆盖，
	// 键的基础层对所有环境生效，按环境不同的值在同一命名空间下用环境列覆盖，
	// 按服务区分用 <service>.runtime，省去每个环境手工建。
	if err := store.EnsureNamespace(context.Background(), configclient.RuntimeNamespace,
		"运行参数覆盖：键名取运行参数白名单，基础层对所有环境生效，按环境覆盖加环境列；项目专属值放 <service>.runtime"); err != nil {
		c.Log.Warn("预建运行参数命名空间失败", zap.Error(err))
	}

	if gov.MasterKey() == "" {
		// 没有主密钥不影响明文配置，但加密项会在保存时失败；提前说清楚，
		// 免得运维在页面上点了"加密存储"才收到报错。
		c.Log.Warn("未配置 TENON_MASTER_KEY，配置中心的加密项不可用",
			zap.String("hint", "导出 TENON_MASTER_KEY=<随机长字符串> 后重启"))
	}

	sh := NewStoreHandler(store, c.Config.App.Env)
	c.Authed(func(g *routekit.Router) {
		g.GET("/gov/config/envs", routekit.Perm("configcenter:config:list"), sh.Envs)
		g.GET("/gov/config/namespaces", routekit.Perm("configcenter:config:list"), sh.Namespaces)
		g.POST("/gov/config/namespaces", routekit.Perm("configcenter:config:update"), sh.CreateNamespace)
		g.DELETE("/gov/config/namespaces/:id", routekit.Perm("configcenter:config:update"), sh.DeleteNamespace)
		g.GET("/gov/config/items", routekit.Perm("configcenter:config:list"), sh.Items)
		g.POST("/gov/config/items", routekit.Perm("configcenter:config:update"), sh.SaveItems)
		g.DELETE("/gov/config/items/:id", routekit.Perm("configcenter:config:update"), sh.DeleteItem)
		g.POST("/gov/config/publish", routekit.Perm("configcenter:config:publish"), sh.Publish)
		g.GET("/gov/config/releases", routekit.Perm("configcenter:config:list"), sh.Releases)
		g.POST("/gov/config/releases/:id/rollback", routekit.Perm("configcenter:config:rollback"), sh.Rollback)
	})
	return nil
}
