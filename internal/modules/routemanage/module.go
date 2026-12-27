package routemanage

import (
	"context"
	"time"

	"go.uber.org/zap"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	"github.com/MITEZ360/tenon/internal/platform/routekit"
)

func init() {
	modulekit.Register(modulekit.Spec{
		Pkg:   "github.com/MITEZ360/tenon/internal/modules/routemanage",
		Name:  "routemanage",
		Label: "路由管理",
		Desc:  "运行时接口清单与鉴权方式：按接口调整鉴权档位、恢复默认，匿名接口需写明理由",
		// 覆盖表随模块创建与销毁。模块被裁掉时表不存在，鉴权完整回落到
		// 代码声明，不会留下"规则还在生效但没人能看"的孤儿配置。
		Models: []any{&model.RoutePolicy{}},
		Menus: []modulekit.Menu{
			modulekit.DirOps,
			{ID: "m_route", Parent: "m_ops", Name: "路由管理", Type: model.MenuPage, Path: "/ops/routes",
				Icon: "route", Perm: "ops:route:list", Sort: 8},
			{ID: "m_route_policy", Parent: "m_route", Name: "调整接口鉴权",
				Type: model.MenuButton, Perm: "ops:route:update"},
		},
		Setup: setup,
	})
}

func setup(c *modulekit.Context) error {
	// 鉴权信息直接读运行时声明，不再从目录或 gin 的处理器名反推。
	routes := func() []routekit.Route {
		if c.Policy == nil {
			return nil
		}
		return c.Policy()
	}
	// grantablePerms 返回角色授权树里能勾到的权限点：权限点挂在菜单上，
	// 没有菜单项就没有授权入口，接口再受控也授不出去。每次现查不缓存，
	// 因为这个列表只随管理页打开被读一次，而管理员可能刚加了按钮。
	grantablePerms := func() map[string]struct{} {
		var codes []string
		if err := c.DB.Model(&model.Menu{}).
			Where("perm IS NOT NULL AND perm <> ''").
			Distinct().Pluck("perm", &codes).Error; err != nil {
			c.Log.Warn("读取可授权权限点失败，跳过可授权校验", zap.Error(err))
			return nil
		}
		if len(codes) == 0 {
			// 首次启动、菜单尚未同步：此时所有接口都会被判成"授不出去"，
			// 是误报，直接跳过校验。
			return nil
		}
		set := make(map[string]struct{}, len(codes))
		for _, v := range codes {
			set[v] = struct{}{}
		}
		return set
	}

	// 鉴权覆盖：写库 + 刷新解析器。平台层通过 Provide 拿到它，反向不依赖本模块。
	pol := NewPolicyService(c.DB, c.Log, c.Notify)
	if c.Resolver != nil {
		pol.Bind(c.Resolver)
	}
	if err := pol.Resync(); err != nil {
		return err
	}
	c.Provide(modulekit.TokenRoutePolicy, pol)
	// 多实例收敛：15 秒重载一次覆盖表，代价是一次几百行的全表读。
	go pol.Watch(context.Background(), 15*time.Second)

	h := NewHandler(NewService(routes, grantablePerms).WithPolicy(pol))
	c.Authed(func(g *routekit.Router) {
		g.GET("/routes", routekit.Perm("ops:route:list"), h.List)
		g.GET("/routes/policies", routekit.Perm("ops:route:list"), h.Policies)
		// 改鉴权方式属于"授权管理自身"：若它自己可以被改成匿名，任何人都能
		// 把管理接口放开，整套 RBAC 就成了摆设。因此写死。
		g.PUT("/routes/policies", routekit.PermLocked("ops:route:update"), h.SetPolicy)
		g.DELETE("/routes/policies", routekit.PermLocked("ops:route:update"), h.ResetPolicy)
	})
	return nil
}
