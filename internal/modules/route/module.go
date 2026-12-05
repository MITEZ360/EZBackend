package route

import (
	"github.com/MITEZ360/tenon/internal/govserver"
	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	"github.com/MITEZ360/tenon/internal/platform/routekit"
)

func init() {
	modulekit.Register(modulekit.Spec{
		Pkg:       "github.com/MITEZ360/tenon/internal/modules/route",
		Name:      "route",
		Label:     "动态路由",
		Desc:      "转发规则、编译校验、灰度发布与回滚；改动不重启网关",
		DependsOn: []string{"registry"},
		Models:    []any{&model.GovRoute{}, &model.GovRelease{}},
		Menus: []modulekit.Menu{
			modulekit.DirGov,
			{ID: "m_gov_routes", Parent: "m_gov", Name: "动态路由", Type: model.MenuPage,
				Path: "/gov/routes", Icon: "route", Perm: "route:rule:list", Sort: 2},
			{ID: "m_gov_route_create", Parent: "m_gov_routes", Name: "新增规则", Type: model.MenuButton, Perm: "route:rule:create"},
			{ID: "m_gov_route_update", Parent: "m_gov_routes", Name: "编辑规则", Type: model.MenuButton, Perm: "route:rule:update"},
			{ID: "m_gov_route_delete", Parent: "m_gov_routes", Name: "删除规则", Type: model.MenuButton, Perm: "route:rule:delete"},
			{ID: "m_gov_route_publish", Parent: "m_gov_routes", Name: "发布规则", Type: model.MenuButton, Perm: "route:rule:publish"},
			{ID: "m_gov_releases", Parent: "m_gov", Name: "发布记录", Type: model.MenuPage,
				Path: "/gov/releases", Icon: "history", Perm: "route:release:list", Sort: 3},
			{ID: "m_gov_release_rollback", Parent: "m_gov_releases", Name: "回滚", Type: model.MenuButton, Perm: "route:release:rollback"},
		},
		Setup: setup,
	})
}

func setup(c *modulekit.Context) error {
	govSrv, _ := modulekit.Need[*govserver.Server](c, modulekit.TokenGovServer)
	svc := NewService(c.DB, c.Log, govSrv)
	h := NewHandler(svc)
	c.Provide(modulekit.TokenRoute, svc)

	c.Authed(func(g *routekit.Router) {
		g.GET("/gov/routes", routekit.Perm("route:rule:list"), h.List)
		g.POST("/gov/routes", routekit.Perm("route:rule:create"), h.Create)
		g.PUT("/gov/routes/:id", routekit.Perm("route:rule:update"), h.Update)
		g.DELETE("/gov/routes/:id", routekit.Perm("route:rule:delete"), h.Delete)
		g.POST("/gov/routes/compile", routekit.Perm("route:rule:list"), h.Compile)
		g.POST("/gov/routes/publish", routekit.Perm("route:rule:publish"), h.Publish)
		g.GET("/gov/releases", routekit.Perm("route:release:list"), h.Releases)
		g.POST("/gov/releases/:id/promote", routekit.Perm("route:rule:publish"), h.Promote)
		g.POST("/gov/releases/:id/rollback", routekit.Perm("route:release:rollback"), h.Rollback)
	})
	return nil
}
