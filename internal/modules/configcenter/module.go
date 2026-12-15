package configcenter

import (
	"context"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	"github.com/MITEZ360/tenon/internal/platform/routekit"
)

func init() {
	// 管理端保存的覆盖值必须在解析 modules.enabled 之前合并进运行配置，
	// 因此注册为早期动作，由框架在开库后立刻执行。首次启动覆盖表还不存在，
	// 直接跳过。
	modulekit.RegisterBootstrap(func(ctx context.Context, db *gorm.DB) error {
		if !db.Migrator().HasTable(&model.RuntimeConfig{}) {
			return nil
		}
		return NewService(db, config.Get(), zap.L()).ApplyFromDB(ctx)
	})

	modulekit.Register(modulekit.Spec{
		Pkg:   "github.com/MITEZ360/tenon/internal/modules/configcenter",
		Name:  "configcenter",
		Label: "运行参数",
		Desc:  "运行时配置的管理端入口。关闭后本页消失，只能改配置文件或直接改数据库里的覆盖表",
		// 覆盖表是模块开关自己的存储位置，必须无条件建表，因此 RuntimeConfig
		// 不在 Models 里声明，而是由框架的底座表维护。
		Models: []any{},
		Menus: []modulekit.Menu{
			modulekit.DirOps,
			{ID: "m_ops_config", Parent: "m_ops", Name: "运行参数", Type: model.MenuPage, Path: "/ops/config",
				Icon: "sliders", Perm: "ops:config:view", Sort: 10},
			{ID: "m_ops_config_update", Parent: "m_ops_config", Name: "保存配置", Type: model.MenuButton, Perm: "ops:config:update"},
			{ID: "m_ops_config_reload", Parent: "m_ops_config", Name: "刷新配置", Type: model.MenuButton, Perm: "ops:config:reload"},
		},
		Setup: setup,
	})
}

// setup 运行时配置中心。
//
// 只管本进程的运行参数（/ops/config）：这些值改完立刻影响当前实例。给业务
// 读取、按服务下发的配置在 govconfig 模块，两者刻意分开——一个属于运维
// 控制台，一个属于治理面，不该被打包进同一个发行版开关。
func setup(c *modulekit.Context) error {
	// 先校验合并后的清单：组名重复、键重复、缺分组这类声明漂移在启动时拦住。
	if err := validateSchema(); err != nil {
		return err
	}
	svc := NewService(c.DB, c.Config, c.Log)
	// 集群的配置下发指令直接调用它的热加载能力。
	c.Provide(modulekit.TokenConfigCenter, svc)
	c.Provide(modulekit.TokenConfigRuntime, configRuntime{svc})

	h := NewHandler(svc)
	c.Authed(func(g *routekit.Router) {
		g.GET("/ops/config/items", routekit.Perm("ops:config:view"), h.List)
		g.PUT("/ops/config/items", routekit.Perm("ops:config:update"), h.Save)
		g.POST("/ops/config/reload", routekit.Perm("ops:config:reload"), h.Reload)
	})
	return nil
}

// configRuntime 把 *Service 的 Reload 收窄成契约签名：模块外只关心"生效了几项"，
// 不该拿到含明细的 Result。嵌入让 Version 等方法自动满足接口，这里只覆盖 Reload。
type configRuntime struct{ *Service }

func (a configRuntime) Reload(ctx context.Context) (int, error) {
	res, err := a.Service.Reload(ctx)
	if err != nil {
		return 0, err
	}
	return len(res.Applied), nil
}
