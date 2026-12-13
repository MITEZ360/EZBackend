package monitor

import (
	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	"github.com/MITEZ360/tenon/internal/platform/routekit"
)

func init() {
	modulekit.Register(modulekit.Spec{
		Pkg:   "github.com/MITEZ360/tenon/internal/modules/monitor",
		Name:  "monitor",
		Label: "系统监控",
		Desc:  "运行时指标与健康检查面板",
		Menus: []modulekit.Menu{
			modulekit.DirOps,
			{ID: "m_monitor", Parent: "m_ops", Name: "服务监控", Type: model.MenuPage, Path: "/ops/monitor",
				Icon: "activity", Perm: "ops:monitor:view", Sort: 6},
			{ID: "m_monitor_restart", Parent: "m_monitor", Name: "重启服务", Type: model.MenuButton, Perm: "ops:monitor:restart"},
		},
		Setup: setup,
	})
}

func setup(c *modulekit.Context) error {
	routes := func() []RouteInfo {
		if c.Routes == nil {
			return nil
		}
		src := c.Routes()
		out := make([]RouteInfo, 0, len(src))
		for _, r := range src {
			out = append(out, RouteInfo{Method: r.Method, Path: r.Path})
		}
		return out
	}
	h := NewHandler(NewService(c.DB, c.Cache, c.Config, routes, c.Restart))
	c.Authed(func(g *routekit.Router) {
		g.GET("/monitor/system", routekit.Perm("ops:monitor:view"), h.System)
		g.GET("/monitor/overview", routekit.Perm("ops:monitor:view"), h.Overview)
		g.GET("/monitor/routes", routekit.Perm("ops:monitor:view"), h.Routes)
		g.POST("/monitor/restart", routekit.Perm("ops:monitor:restart"), h.Restart)
	})
	return nil
}
